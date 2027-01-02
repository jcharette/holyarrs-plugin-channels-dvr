package scanner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
	"holyarrs-plugin-channels-dvr/internal/match"
)

// Opportunity describes a single missing library title/episode or upgradeable
// copy that has an upcoming broadcast on Channels DVR.
type Opportunity struct {
	Key            string `json:"key"`
	Kind           string `json:"kind"`       // "missing" or "upgrade"
	MediaKind      string `json:"media_kind"` // "movie" or "show"
	TitleID        int64  `json:"title_id"`
	TitleName      string `json:"title_name"`
	Year           int    `json:"year,omitempty"`
	Season         int    `json:"season,omitempty"`
	Episode        int    `json:"episode,omitempty"`
	EpisodeTitle   string `json:"episode_title,omitempty"`
	SlotID         int64  `json:"slot_id,omitempty"`
	CurrentQuality string `json:"current_quality,omitempty"`
	BroadcastLabel string `json:"broadcast_label"`
	BroadcastRes   int    `json:"broadcast_res"`
	SourceBadge    string `json:"source_badge"`
	IsFAST         bool   `json:"is_fast,omitempty"`
	Channel        string `json:"channel"`
	Time           int64  `json:"time"`
	Duration       int64  `json:"duration"`
	AiringRef      string `json:"airing_ref"`
	HighConfidence bool   `json:"high_confidence"`
	Scheduled      bool   `json:"scheduled,omitempty"`
	AutoScheduled  bool   `json:"auto_scheduled,omitempty"`
	JobID          string `json:"job_id,omitempty"`
	Dismissed      bool   `json:"dismissed,omitempty"`
}

// ScanResult holds the latest whole-library scan output and diagnostics.
type ScanResult struct {
	Running        bool          `json:"running"`
	ScannedAt      int64         `json:"scanned_at,omitempty"`
	DurationMs     int64         `json:"duration_ms,omitempty"`
	WindowHours    int           `json:"window_hours"`
	AutoRecordMode string        `json:"auto_record_mode"`
	DevicesScanned int           `json:"devices_scanned"`
	AiringsChecked int           `json:"airings_checked"`
	LibraryTitles  int           `json:"library_titles"`
	MissingCount   int           `json:"missing_count"`
	UpgradeCount   int           `json:"upgrade_count"`
	AutoScheduled  int           `json:"auto_scheduled"`
	Error          string        `json:"error,omitempty"`
	Opportunities  []Opportunity `json:"opportunities"`
}

type candidateAiring struct {
	airing      channels.Airing
	badge       string
	isFAST      bool
	coolingDown bool
	est         match.QualityEstimate
}

// Manager scans the HolyArrs library against streamed Channels DVR device guides.
type Manager struct {
	cfg    config.Config
	dvr    *channels.Client
	cache  *channels.Cache
	ha     *holyarrs.Client
	filter *match.SourceFilter
	state  *stateStore
	log    *slog.Logger
	now    func() time.Time

	scanMu sync.Mutex
	mu     sync.RWMutex
	latest ScanResult
}

// NewManager constructs a whole-library scanner Manager.
func NewManager(cfg config.Config, dvr *channels.Client, cache *channels.Cache, ha *holyarrs.Client, filter *match.SourceFilter, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{
		cfg:    cfg,
		dvr:    dvr,
		cache:  cache,
		ha:     ha,
		filter: filter,
		state:  newStateStore(cfg.DataDir),
		log:    log,
		now:    time.Now,
		latest: ScanResult{
			WindowHours:    cfg.ScanWindowHours,
			AutoRecordMode: cfg.AutoRecordMode,
			Opportunities:  []Opportunity{},
		},
	}
}

// SetNow overrides the clock for deterministic tests.
func (m *Manager) SetNow(fn func() time.Time) {
	if fn != nil {
		m.now = fn
	}
}

// IsUpgradeJob reports whether jobID was scheduled by the scanner as an upgrade.
func (m *Manager) IsUpgradeJob(jobID string) bool {
	return m.state.isUpgradeJob(jobID)
}

// IsAutoJob reports whether jobID was auto-scheduled by the scanner.
func (m *Manager) IsAutoJob(jobID string) bool {
	return m.state.isAutoJob(jobID)
}

// NoteJobCancelled clears a tracked job and suppresses re-scheduling if it was auto-scheduled.
func (m *Manager) NoteJobCancelled(jobID string) {
	oppKey, auto := m.state.noteJobCancelled(jobID, m.now())
	if oppKey == "" {
		return
	}
	m.mu.Lock()
	for i := range m.latest.Opportunities {
		o := &m.latest.Opportunities[i]
		if o.JobID == jobID || o.Key == oppKey {
			o.Scheduled = false
			o.AutoScheduled = false
			o.JobID = ""
			if auto {
				o.Dismissed = true
			}
		}
	}
	m.mu.Unlock()
}

// Snapshot returns the most recent cached ScanResult.
func (m *Manager) Snapshot() ScanResult {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.latest
	out.Opportunities = slices.Clone(m.latest.Opportunities)
	if out.Opportunities == nil {
		out.Opportunities = []Opportunity{}
	}
	for i := range out.Opportunities {
		if m.state.isDismissed(out.Opportunities[i].Key) {
			out.Opportunities[i].Dismissed = true
		}
	}
	return out
}

// StartAsync launches Scan(ctx) in a background goroutine if no scan is running.
func (m *Manager) StartAsync(ctx context.Context) bool {
	if !m.scanMu.TryLock() {
		return false
	}
	m.mu.Lock()
	m.latest.Running = true
	m.latest.Error = ""
	m.mu.Unlock()
	go func() {
		defer m.scanMu.Unlock()
		m.scanLocked(ctx)
	}()
	return true
}

// Scan runs a whole-library scan synchronously, returning the updated ScanResult.
func (m *Manager) Scan(ctx context.Context) ScanResult {
	m.scanMu.Lock()
	defer m.scanMu.Unlock()
	m.mu.Lock()
	m.latest.Running = true
	m.latest.Error = ""
	m.mu.Unlock()
	return m.scanLocked(ctx)
}

func (m *Manager) scanLocked(ctx context.Context) ScanResult {
	start := m.now()
	res := ScanResult{
		Running:        false,
		ScannedAt:      start.Unix(),
		WindowHours:    m.cfg.ScanWindowHours,
		AutoRecordMode: m.cfg.AutoRecordMode,
		Opportunities:  []Opportunity{},
	}
	finish := func(err error) ScanResult {
		if err != nil {
			res.Error = err.Error()
		}
		res.DurationMs = m.now().Sub(start).Milliseconds()
		res.MissingCount = 0
		res.UpgradeCount = 0
		for _, o := range res.Opportunities {
			if o.Dismissed {
				continue
			}
			if o.Kind == "missing" {
				res.MissingCount++
			} else if o.Kind == "upgrade" {
				res.UpgradeCount++
			}
		}
		m.mu.Lock()
		m.latest = res
		m.mu.Unlock()
		return res
	}

	titles, err := m.ha.ListTitlesBrief(ctx)
	if err != nil {
		return finish(fmt.Errorf("load library titles: %w", err))
	}
	libIdx := make(map[string][]holyarrs.BriefTitle)
	titleByID := make(map[int64]holyarrs.BriefTitle, len(titles))
	for _, t := range titles {
		lk := strings.ToLower(strings.TrimSpace(t.Kind))
		if lk != "movie" && lk != "show" {
			continue
		}
		t.Kind = lk
		norm := match.NormalizeTitle(t.Name)
		if norm == "" {
			continue
		}
		libIdx[norm] = append(libIdx[norm], t)
		titleByID[t.ID] = t
		res.LibraryTitles++
	}
	if len(libIdx) == 0 {
		return finish(nil)
	}

	devices, err := m.dvr.Devices(ctx)
	if err != nil {
		return finish(fmt.Errorf("list Channels DVR devices: %w", err))
	}
	m.filter.SetDevices(devices)
	curSnap := m.cache.Snapshot()
	m.filter.NoteJobs(curSnap.Jobs, curSnap.Files, start)

	nowSec := start.Unix()
	windowSec := int64(m.cfg.ScanWindowHours) * 3600
	if windowSec <= 0 {
		windowSec = int64(config.DefaultScanWindowHours) * 3600
	}
	maxTime := nowSec + windowSec

	matchedAirings := make(map[int64][]candidateAiring)
	for _, dev := range devices {
		if ctx.Err() != nil {
			return finish(ctx.Err())
		}
		if dev.DeviceID == "" || bool(dev.Disabled) || m.filter.ExcludedName(dev.DeviceID) || m.filter.ExcludedName(dev.FriendlyName) {
			continue
		}
		res.DevicesScanned++
		devHint := strings.TrimSpace(dev.DeviceID + " " + dev.FriendlyName)
		err := m.dvr.StreamDeviceGuide(ctx, dev.DeviceID, windowSec, func(a channels.Airing) bool {
			if ctx.Err() != nil {
				return false
			}
			res.AiringsChecked++
			if a.Time <= nowSec || a.Time > maxTime {
				return true
			}
			if m.filter.Excluded(a) || isPlaceholderTitle(a.Title) {
				return true
			}
			cat := match.AiringCategory(a)
			if cat != "movie" && cat != "show" {
				return true
			}
			if cat == "show" && (a.SeasonNumber <= 0 || a.EpisodeNumber <= 0) {
				return true
			}

			norm := match.NormalizeTitle(a.Title)
			cands := libIdx[norm]
			if len(cands) == 0 && cat == "movie" {
				if idx := strings.IndexByte(a.Title, ':'); idx > 0 {
					cands = libIdx[match.NormalizeTitle(a.Title[:idx])]
				}
			}
			if len(cands) == 0 {
				return true
			}

			var matchingIDs []int64
			for _, t := range cands {
				if t.Kind == cat {
					matchingIDs = append(matchingIDs, t.ID)
				}
			}
			if len(matchingIDs) == 0 {
				return true
			}

			// Extract source/quality hints before stripping Raw to keep memory bounded.
			badge := match.SourceBadgeWithHint(a, devHint)
			cand := candidateAiring{
				badge:       badge,
				isFAST:      match.IsFASTBadge(badge),
				coolingDown: m.filter.ChannelInCooldown(a.Channel, start),
				est:         match.EstimateQuality(a),
			}
			a.Raw = nil
			cand.airing = a

			for _, id := range matchingIDs {
				matchedAirings[id] = append(matchedAirings[id], cand)
			}
			return true
		})
		if err != nil {
			m.log.Warn("guide stream failed for device", "device", logSafe(dev.DeviceID), "err", logSafe(err.Error()))
		}
	}

	snap := m.cache.Snapshot()
	schedByKey, activeJobIDs := indexScheduled(snap, nowSec)
	recordedByKey := indexRecorded(snap)
	tracked := m.state.trackedSnapshot()

	for titleID, cands := range matchedAirings {
		if ctx.Err() != nil {
			return finish(ctx.Err())
		}
		t := titleByID[titleID]
		if t.Kind == "movie" {
			if opp, ok := m.evalMovie(ctx, t, cands, schedByKey, recordedByKey); ok {
				res.Opportunities = append(res.Opportunities, opp)
			}
		} else {
			opps := m.evalShow(ctx, t, cands, schedByKey, recordedByKey)
			res.Opportunities = append(res.Opportunities, opps...)
		}
	}

	slices.SortFunc(res.Opportunities, func(a, b Opportunity) int {
		if a.Kind != b.Kind {
			if a.Kind == "missing" {
				return -1
			}
			return 1
		}
		if a.IsFAST != b.IsFAST {
			if !a.IsFAST {
				return -1
			}
			return 1
		}
		if a.BroadcastRes != b.BroadcastRes {
			if a.BroadcastRes > b.BroadcastRes {
				return -1
			}
			return 1
		}
		if a.Time != b.Time {
			if a.Time < b.Time {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.TitleName), strings.ToLower(b.TitleName))
	})

	// Guarded auto-scheduling.
	if m.cfg.AutoRecordMode == config.AutoRecordMissing || m.cfg.AutoRecordMode == config.AutoRecordMissingAndUpgrades {
		activeAutoJobs := 0
		activeTrackedKeys := make(map[string]bool)
		for jobID, tj := range tracked {
			if !activeJobIDs[jobID] {
				continue
			}
			if tj.Auto {
				activeAutoJobs++
			}
			if tj.OpportunityKey != "" {
				activeTrackedKeys[tj.OpportunityKey] = true
			}
		}

		for i := range res.Opportunities {
			if res.AutoScheduled >= m.cfg.AutoRecordMaxPerScan || activeAutoJobs >= m.cfg.AutoRecordMaxPending {
				break
			}
			if ctx.Err() != nil {
				break
			}
			opp := &res.Opportunities[i]
			if opp.Kind == "upgrade" && m.cfg.AutoRecordMode != config.AutoRecordMissingAndUpgrades {
				continue
			}
			if opp.Scheduled || opp.Dismissed || activeTrackedKeys[opp.Key] || !opp.HighConfidence {
				continue
			}
			if m.filter.ChannelInCooldown(opp.Channel, m.now()) {
				continue
			}
			ar, ok := m.cache.LookupAiring(opp.AiringRef)
			if !ok || ar.Time <= m.now().Unix() {
				continue
			}
			job, err := m.scheduleAiring(ctx, ar)
			if err != nil {
				m.log.Warn("auto-schedule failed", "key", logSafe(opp.Key), "title", logSafe(opp.TitleName), "err", logSafe(err.Error()))
				continue
			}
			m.state.trackJob(TrackedJob{
				JobID:          job.ID,
				OpportunityKey: opp.Key,
				AiringRef:      opp.AiringRef,
				TitleID:        opp.TitleID,
				SlotID:         opp.SlotID,
				Season:         opp.Season,
				Episode:        opp.Episode,
				IsUpgrade:      opp.Kind == "upgrade",
				Auto:           true,
				ScheduledAt:    m.now(),
			})
			opp.Scheduled = true
			opp.AutoScheduled = true
			opp.JobID = job.ID
			activeTrackedKeys[opp.Key] = true
			activeAutoJobs++
			res.AutoScheduled++
			m.log.Info("auto-scheduled recording", "job_id", logSafe(job.ID), "kind", logSafe(opp.Kind), "title", logSafe(opp.TitleName), "channel", logSafe(opp.Channel))
		}
		if res.AutoScheduled > 0 {
			m.cache.Refresh(ctx)
		}
	}

	return finish(nil)
}

func (m *Manager) evalMovie(ctx context.Context, t holyarrs.BriefTitle, cands []candidateAiring, schedByKey, recordedByKey map[string]string) (Opportunity, bool) {
	if len(t.Slots) > 0 && allSlotsSkipped(t.Slots) {
		return Opportunity{}, false
	}
	sum, err := m.ha.GetTitle(ctx, t.ID)
	if err != nil {
		return Opportunity{}, false
	}
	if sum.KeepUpToDate != nil && !*sum.KeepUpToDate {
		return Opportunity{}, false
	}
	copies, err := m.ha.GetTitleCopies(ctx, t.ID)
	if err != nil {
		return Opportunity{}, false
	}

	var mainVer *holyarrs.CopyVersion
	for i := range copies.Versions {
		v := &copies.Versions[i]
		if (v.IsMain || v.Main) && v.SlotID > 0 {
			mainVer = v
			break
		}
	}
	if mainVer == nil {
		for i := range copies.Versions {
			v := &copies.Versions[i]
			if v.IsMain || v.Main {
				mainVer = v
				break
			}
		}
	}
	if mainVer == nil && len(copies.Versions) > 0 {
		mainVer = &copies.Versions[0]
	}
	var slotID int64
	if mainVer != nil {
		if mainVer.LookOnly || (mainVer.KeepUpToDate != nil && !*mainVer.KeepUpToDate) {
			return Opportunity{}, false
		}
		slotID = mainVer.SlotID
	}

	var bestFile *holyarrs.CopyFile
	for i := range copies.Files {
		cf := &copies.Files[i]
		if cf.State != "present" {
			continue
		}
		if bestFile == nil || cf.Quality.Resolution >= bestFile.Quality.Resolution {
			bestFile = cf
		}
	}

	// Filter candidates by release year when both sides know it.
	filtered := make([]candidateAiring, 0, len(cands))
	for _, c := range cands {
		ay := match.AiringYear(c.airing)
		if sum.Year > 0 && ay > 0 && ay != sum.Year {
			continue
		}
		filtered = append(filtered, c)
	}
	if len(filtered) == 0 {
		return Opportunity{}, false
	}

	kind := "missing"
	curQual := ""
	var pool []candidateAiring
	if bestFile == nil {
		pool = filtered
	} else {
		if bestFile.Protected {
			return Opportunity{}, false
		}
		kind = "upgrade"
		curQual = formatQuality(bestFile.Quality)
		for _, c := range filtered {
			if c.isFAST {
				continue
			}
			if match.LikelyUpgrade(bestFile.Quality.Resolution, bestFile.Quality.Source, c.est) {
				pool = append(pool, c)
			}
		}
	}
	if len(pool) == 0 {
		return Opportunity{}, false
	}

	best := pickBestCandidate(pool)
	ref := m.cache.RememberAiring(best.airing)
	ay := match.AiringYear(best.airing)
	highConf := sum.Year == 0 || ay == sum.Year
	key := fmt.Sprintf("movie:%d", t.ID)

	schedKey := airingMatchKey("movie", t.Name, sum.Year, 0, 0)
	jobID := schedByKey[schedKey]
	if jobID == "" {
		jobID = schedByKey[ref]
	}
	alreadyRecorded := recordedByKey[schedKey] != ""
	if alreadyRecorded && kind == "missing" {
		return Opportunity{}, false
	}

	return Opportunity{
		Key:            key,
		Kind:           kind,
		MediaKind:      "movie",
		TitleID:        t.ID,
		TitleName:      t.Name,
		Year:           sum.Year,
		SlotID:         slotID,
		CurrentQuality: curQual,
		BroadcastLabel: best.est.Label,
		BroadcastRes:   best.est.Resolution,
		SourceBadge:    best.badge,
		IsFAST:         best.isFAST,
		Channel:        best.airing.Channel,
		Time:           best.airing.Time,
		Duration:       best.airing.Duration,
		AiringRef:      ref,
		HighConfidence: highConf,
		Scheduled:      jobID != "",
		JobID:          jobID,
		Dismissed:      m.state.isDismissed(key),
	}, true
}

func episodeSlotKept(ep holyarrs.EpisodeView, sl holyarrs.EpisodeSlot) bool {
	if sl.KeepUpToDate != nil {
		return *sl.KeepUpToDate
	}
	return ep.KeepUpToDate
}

func (m *Manager) evalShow(ctx context.Context, t holyarrs.BriefTitle, cands []candidateAiring, schedByKey, recordedByKey map[string]string) []Opportunity {
	if sum, err := m.ha.GetTitle(ctx, t.ID); err == nil && sum.KeepUpToDate != nil && !*sum.KeepUpToDate {
		return nil
	}
	eps, err := m.ha.GetTitleEpisodesWithFiles(ctx, t.ID)
	if err != nil {
		return nil
	}
	epBySE := make(map[[2]int]holyarrs.EpisodeView, len(eps))
	for _, ep := range eps {
		epBySE[[2]int{ep.Season, ep.Episode}] = ep
	}

	bySE := make(map[[2]int][]candidateAiring)
	for _, c := range cands {
		se := [2]int{c.airing.SeasonNumber, c.airing.EpisodeNumber}
		if _, ok := epBySE[se]; !ok {
			continue
		}
		bySE[se] = append(bySE[se], c)
	}

	var out []Opportunity
	for se, group := range bySE {
		ep := epBySE[se]
		if ep.Dropped || len(ep.Slots) == 0 {
			continue
		}
		sl := ep.Slots[0]
		if !episodeSlotKept(ep, sl) {
			continue
		}
		switch sl.State {
		case "not_out_yet", "downloading", "importing", "removed", "rejected":
			continue
		}

		kind := ""
		curQual := ""
		var pool []candidateAiring
		if sl.FileID == nil || sl.FileMissing || sl.State == "wanted" {
			kind = "missing"
			pool = group
		} else if sl.File != nil && !sl.File.Protected && !sl.GoodEnough {
			kind = "upgrade"
			curQual = formatQuality(sl.File.Quality)
			for _, c := range group {
				if c.isFAST {
					continue
				}
				if match.LikelyUpgrade(sl.File.Quality.Resolution, sl.File.Quality.Source, c.est) {
					pool = append(pool, c)
				}
			}
		} else {
			continue
		}
		if len(pool) == 0 {
			continue
		}

		best := pickBestCandidate(pool)
		ref := m.cache.RememberAiring(best.airing)
		key := fmt.Sprintf("ep:%d:S%dE%d", t.ID, ep.Season, ep.Episode)
		schedKey := airingMatchKey("show", t.Name, 0, ep.Season, ep.Episode)
		jobID := schedByKey[schedKey]
		if jobID == "" {
			jobID = schedByKey[ref]
		}
		if recordedByKey[schedKey] != "" && kind == "missing" {
			continue
		}

		out = append(out, Opportunity{
			Key:            key,
			Kind:           kind,
			MediaKind:      "show",
			TitleID:        t.ID,
			TitleName:      t.Name,
			Season:         ep.Season,
			Episode:        ep.Episode,
			EpisodeTitle:   best.airing.EpisodeTitle,
			SlotID:         sl.ID,
			CurrentQuality: curQual,
			BroadcastLabel: best.est.Label,
			BroadcastRes:   best.est.Resolution,
			SourceBadge:    best.badge,
			IsFAST:         best.isFAST,
			Channel:        best.airing.Channel,
			Time:           best.airing.Time,
			Duration:       best.airing.Duration,
			AiringRef:      ref,
			HighConfidence: true,
			Scheduled:      jobID != "",
			JobID:          jobID,
			Dismissed:      m.state.isDismissed(key),
		})
	}
	return out
}

// RecordOpportunity manually schedules an opportunity and tracks it so
// finished upgrade recordings can auto-import with Replace: true.
func (m *Manager) RecordOpportunity(ctx context.Context, ref, key string, titleID, slotID int64, season, episode int, isUpgrade bool) (channels.Job, error) {
	if strings.TrimSpace(ref) == "" {
		return channels.Job{}, errors.New("missing airing reference")
	}
	ar, ok := m.cache.LookupAiring(ref)
	if !ok {
		return channels.Job{}, errors.New("airing no longer cached; run Scan Now and try again")
	}
	job, err := m.scheduleAiring(ctx, ar)
	if err != nil {
		return channels.Job{}, err
	}
	m.state.trackJob(TrackedJob{
		JobID:          job.ID,
		OpportunityKey: key,
		AiringRef:      ref,
		TitleID:        titleID,
		SlotID:         slotID,
		Season:         season,
		Episode:        episode,
		IsUpgrade:      isUpgrade,
		Auto:           false,
		ScheduledAt:    m.now(),
	})
	m.mu.Lock()
	for i := range m.latest.Opportunities {
		if m.latest.Opportunities[i].Key == key || m.latest.Opportunities[i].AiringRef == ref {
			m.latest.Opportunities[i].Scheduled = true
			m.latest.Opportunities[i].JobID = job.ID
		}
	}
	m.mu.Unlock()
	return job, nil
}

// DismissOpportunity persists dismissal of key so it stays hidden and won't auto-record.
func (m *Manager) DismissOpportunity(key string) {
	m.state.dismiss(key, m.now())
	m.mu.Lock()
	for i := range m.latest.Opportunities {
		if m.latest.Opportunities[i].Key == key {
			m.latest.Opportunities[i].Dismissed = true
		}
	}
	m.recountLocked()
	m.mu.Unlock()
}

// DismissGroup persists dismissal for all opportunities of titleID within the
// specified kind ("missing"/"upgrade", or "" for any) and FAST tier.
func (m *Manager) DismissGroup(titleID int64, kind string, isFAST bool) int {
	var keys []string
	m.mu.Lock()
	for i := range m.latest.Opportunities {
		o := &m.latest.Opportunities[i]
		if o.TitleID != titleID || o.Dismissed || o.IsFAST != isFAST {
			continue
		}
		if kind != "" && o.Kind != kind {
			continue
		}
		o.Dismissed = true
		keys = append(keys, o.Key)
	}
	m.recountLocked()
	m.mu.Unlock()
	m.state.dismissMany(keys, m.now())
	return len(keys)
}

func (m *Manager) recountLocked() {
	m.latest.MissingCount = 0
	m.latest.UpgradeCount = 0
	for _, o := range m.latest.Opportunities {
		if o.Dismissed {
			continue
		}
		if o.Kind == "missing" {
			m.latest.MissingCount++
		} else if o.Kind == "upgrade" {
			m.latest.UpgradeCount++
		}
	}
}

func (m *Manager) scheduleAiring(ctx context.Context, ar channels.Airing) (channels.Job, error) {
	chs := ar.Channels
	if len(chs) == 0 && ar.Channel != "" {
		chs = []string{ar.Channel}
	}
	name := ar.Title
	if ar.EpisodeTitle != "" {
		name = ar.Title + " - " + ar.EpisodeTitle
	}
	return m.dvr.ScheduleJob(ctx, channels.NewJobRequest{
		Name:         name,
		Time:         ar.Time,
		Duration:     ar.Duration,
		Channels:     chs,
		PaddingStart: int64(m.cfg.PaddingStartSec),
		PaddingEnd:   int64(m.cfg.PaddingEndSec),
		Airing:       ar,
	})
}

func pickBestCandidate(cands []candidateAiring) candidateAiring {
	best := cands[0]
	for _, c := range cands[1:] {
		if betterCandidate(c, best) {
			best = c
		}
	}
	return best
}

func betterCandidate(a, b candidateAiring) bool {
	if a.coolingDown != b.coolingDown {
		return !a.coolingDown
	}
	if a.isFAST != b.isFAST {
		return !a.isFAST
	}
	if a.est.Resolution != b.est.Resolution {
		return a.est.Resolution > b.est.Resolution
	}
	return a.airing.Time < b.airing.Time
}

func allSlotsSkipped(slots []holyarrs.BriefSlot) bool {
	for _, s := range slots {
		switch s.State {
		case "not_out_yet", "downloading", "importing", "removed", "rejected":
		default:
			return false
		}
	}
	return true
}

func formatQuality(q holyarrs.TitleQuality) string {
	var parts []string
	if q.Resolution > 0 {
		parts = append(parts, fmt.Sprintf("%dp", q.Resolution))
	}
	if s := strings.TrimSpace(q.Source); s != "" {
		parts = append(parts, strings.ToUpper(s))
	}
	if len(parts) == 0 {
		return "Unknown"
	}
	return strings.Join(parts, " ")
}

func indexScheduled(snap channels.Snapshot, nowSec int64) (map[string]string, map[string]bool) {
	byKey := make(map[string]string, len(snap.Jobs)*2)
	activeIDs := make(map[string]bool, len(snap.Jobs))
	for _, j := range snap.Jobs {
		if j.Skipped || j.Failed || j.Dead || j.Time+j.Duration < nowSec {
			continue
		}
		activeIDs[j.ID] = true
		byKey[channels.AiringRef(j.Airing)] = j.ID
		cat := match.AiringCategory(j.Airing)
		if cat == "movie" {
			k := airingMatchKey("movie", j.Airing.Title, match.AiringYear(j.Airing), 0, 0)
			if k != "" {
				byKey[k] = j.ID
			}
		} else if cat == "show" && j.Airing.SeasonNumber > 0 && j.Airing.EpisodeNumber > 0 {
			k := airingMatchKey("show", j.Airing.Title, 0, j.Airing.SeasonNumber, j.Airing.EpisodeNumber)
			if k != "" {
				byKey[k] = j.ID
			}
		}
	}
	return byKey, activeIDs
}

func indexRecorded(snap channels.Snapshot) map[string]string {
	byKey := make(map[string]string, len(snap.Files))
	for _, f := range snap.Files {
		if f.Deleted || f.IsPartial() {
			continue
		}
		cat := match.AiringCategory(f.Airing)
		if cat == "movie" {
			k := airingMatchKey("movie", f.Airing.Title, match.AiringYear(f.Airing), 0, 0)
			if k != "" {
				byKey[k] = f.ID
			}
		} else if cat == "show" && f.Airing.SeasonNumber > 0 && f.Airing.EpisodeNumber > 0 {
			k := airingMatchKey("show", f.Airing.Title, 0, f.Airing.SeasonNumber, f.Airing.EpisodeNumber)
			if k != "" {
				byKey[k] = f.ID
			}
		}
	}
	return byKey
}

func airingMatchKey(kind, title string, year, season, episode int) string {
	norm := match.NormalizeTitle(title)
	if norm == "" {
		return ""
	}
	if kind == "movie" {
		if year > 0 {
			return "m|" + norm + "|" + strconv.Itoa(year)
		}
		return "m|" + norm
	}
	return fmt.Sprintf("s|%s|%d|%d", norm, season, episode)
}

func isPlaceholderTitle(title string) bool {
	switch match.NormalizeTitle(title) {
	case "event ended", "event not started", "no event scheduled", "off air", "sign off":
		return true
	}
	return false
}

var logReplacer = strings.NewReplacer("\r", "", "\n", "")

func logSafe(s string) string {
	return logReplacer.Replace(s)
}
