package reqwatch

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

const (
	maxAsksProcessed  = 200
	maxAiringsPerAsk  = 25
	stateAsked        = "asked"
	stateApproved     = "approved"
	status4KManual    = "4k_manual_only"
	statusHasDownload = "has_download"
	statusWaiting     = "waiting_delay"
)

// RequestAiring is one upcoming Channels DVR airing matched to a HolyArrs request.
type RequestAiring struct {
	Ref           string `json:"ref"`
	Channel       string `json:"channel"`
	SourceBadge   string `json:"source_badge"`
	IsFAST        bool   `json:"is_fast,omitempty"`
	Time          int64  `json:"time"`
	Duration      int64  `json:"duration"`
	Title         string `json:"title"`
	EpisodeTitle  string `json:"episode_title,omitempty"`
	SeasonNumber  int    `json:"season_number,omitempty"`
	EpisodeNumber int    `json:"episode_number,omitempty"`
	QualityLabel  string `json:"quality_label,omitempty"`
	BroadcastRes  int    `json:"broadcast_res"`
	Confidence    string `json:"confidence"`
	Reason        string `json:"reason,omitempty"`
	Scheduled     bool   `json:"scheduled,omitempty"`
	JobID         string `json:"job_id,omitempty"`
	AutoScheduled bool   `json:"auto_scheduled,omitempty"`
}

// RequestMatch pairs a pending or approved HolyArrs request with its upcoming DVR airings.
type RequestMatch struct {
	AskID             int64           `json:"ask_id"`
	Kind              string          `json:"kind"`
	Name              string          `json:"name"`
	Year              int             `json:"year,omitempty"`
	State             string          `json:"state"`
	StateLabel        string          `json:"state_label"`
	TitleID           int64           `json:"title_id,omitempty"`
	SeasonWords       string          `json:"season_words,omitempty"`
	Seasons           []int           `json:"seasons,omitempty"`
	FutureOnly        bool            `json:"future_only,omitempty"`
	FourK             bool            `json:"four_k,omitempty"`
	QualityName       string          `json:"quality_name,omitempty"`
	AskedBy           string          `json:"asked_by,omitempty"`
	AskedAt           int64           `json:"asked_at,omitempty"`
	DecidedAt         int64           `json:"decided_at,omitempty"`
	HasActiveDownload bool            `json:"has_active_download,omitempty"`
	StepKind          string          `json:"step_kind,omitempty"`
	StepText          string          `json:"step_text,omitempty"`
	Problem           string          `json:"problem,omitempty"`
	AutoEligible      bool            `json:"auto_eligible,omitempty"`
	AutoStatus        string          `json:"auto_status,omitempty"`
	DirectCount       int             `json:"direct_count"`
	FASTCount         int             `json:"fast_count"`
	ScheduledCount    int             `json:"scheduled_count"`
	Dismissed         bool            `json:"dismissed,omitempty"`
	Airings           []RequestAiring `json:"airings"`
}

// Snapshot holds the latest request-matching results and diagnostics.
type Snapshot struct {
	Running          bool           `json:"running"`
	UpdatedAt        int64          `json:"updated_at,omitempty"`
	DurationMs       int64          `json:"duration_ms,omitempty"`
	AutoMode         string         `json:"auto_mode"`
	FallbackDelayMin int            `json:"fallback_delay_min"`
	PendingCount     int            `json:"pending_count"`
	ApprovedCount    int            `json:"approved_count"`
	AiringSoonCount  int            `json:"airing_soon_count"`
	AutoScheduled    int            `json:"auto_scheduled"`
	Error            string         `json:"error,omitempty"`
	Requests         []RequestMatch `json:"requests"`
}

// Manager matches open HolyArrs requests against Channels DVR airings and optionally auto-schedules.
type Manager struct {
	cfg    config.Config
	dvr    *channels.Client
	cache  *channels.Cache
	ha     *holyarrs.Client
	filter *match.SourceFilter
	state  *stateStore
	log    *slog.Logger
	now    func() time.Time

	syncMu sync.Mutex
	mu     sync.RWMutex
	latest Snapshot
}

// NewManager constructs a request watcher Manager.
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
		latest: Snapshot{
			AutoMode:         cfg.AutoRecordRequests,
			FallbackDelayMin: cfg.RequestFallbackDelayMin,
			Requests:         []RequestMatch{},
		},
	}
}

// SetNow overrides the clock for deterministic tests.
func (m *Manager) SetNow(fn func() time.Time) {
	if fn != nil {
		m.now = fn
	}
}

// IsAutoJob reports whether jobID was auto-scheduled by request watching.
func (m *Manager) IsAutoJob(jobID string) bool {
	return m.state.isAutoJob(jobID)
}

// Snapshot returns a shallow copy of the most recent request match snapshot.
func (m *Manager) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := m.latest
	if m.latest.Requests != nil {
		out.Requests = make([]RequestMatch, len(m.latest.Requests))
		for i, r := range m.latest.Requests {
			cp := r
			if r.Airings != nil {
				cp.Airings = slices.Clone(r.Airings)
			}
			out.Requests[i] = cp
		}
	} else {
		out.Requests = []RequestMatch{}
	}
	return out
}

// AiringSoonCount returns the number of non-dismissed open requests with upcoming airings.
func (m *Manager) AiringSoonCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.latest.AiringSoonCount
}

// StartAsync launches Sync in a background goroutine if one is not already running.
func (m *Manager) StartAsync(ctx context.Context) bool {
	m.mu.RLock()
	running := m.latest.Running
	m.mu.RUnlock()
	if running {
		return false
	}
	go func() {
		m.Sync(ctx)
	}()
	return true
}

// Sync queries HolyArrs open requests, matches them to upcoming Channels DVR airings,
// and optionally auto-schedules qualifying approved requests.
func (m *Manager) Sync(ctx context.Context) Snapshot {
	if !m.syncMu.TryLock() {
		return m.Snapshot()
	}
	defer m.syncMu.Unlock()

	start := m.now()
	m.mu.Lock()
	m.latest.Running = true
	m.latest.Error = ""
	m.latest.AutoMode = m.cfg.AutoRecordRequests
	m.latest.FallbackDelayMin = m.cfg.RequestFallbackDelayMin
	m.mu.Unlock()

	res := Snapshot{
		AutoMode:         m.cfg.AutoRecordRequests,
		FallbackDelayMin: m.cfg.RequestFallbackDelayMin,
		Requests:         []RequestMatch{},
	}

	pending, err := m.ha.ListAsks(ctx, stateAsked)
	if err != nil {
		res.Error = fmt.Sprintf("list pending requests: %v", err)
		return m.finishSync(start, res)
	}
	approved, err := m.ha.ListAsks(ctx, stateApproved)
	if err != nil {
		res.Error = fmt.Sprintf("list approved requests: %v", err)
		return m.finishSync(start, res)
	}

	asks := make([]holyarrs.Ask, 0, min(len(pending)+len(approved), maxAsksProcessed))
	for _, a := range append(pending, approved...) {
		if len(asks) >= maxAsksProcessed {
			break
		}
		k := strings.ToLower(strings.TrimSpace(a.Kind))
		if k != "movie" && k != "show" {
			continue
		}
		asks = append(asks, a)
	}

	snap := m.cache.Snapshot()
	if snap.UpdatedAt.IsZero() {
		snap = m.cache.Refresh(ctx)
	}
	if len(snap.Devices) > 0 {
		m.filter.SetDevices(snap.Devices)
	}
	m.filter.NoteJobs(snap.Jobs, snap.Files, start)
	nowSec := start.Unix()
	activeJobByChanTime := make(map[string]string, len(snap.Jobs))
	activeJobIDs := make(map[string]bool, len(snap.Jobs))
	for _, j := range snap.Jobs {
		if j.Skipped || j.Failed || j.Dead || j.Time+j.Duration < nowSec {
			continue
		}
		activeJobIDs[j.ID] = true
		ch := j.Airing.Channel
		if ch == "" && len(j.Channels) > 0 {
			ch = j.Channels[0]
		}
		if ch != "" {
			activeJobByChanTime[chanTimeKey(ch, j.Time)] = j.ID
		}
	}

	tracked := m.state.trackedJobs()
	delay := time.Duration(m.cfg.RequestFallbackDelayMin) * time.Minute
	matches := make([]RequestMatch, 0, len(asks))

	for _, ask := range asks {
		if ctx.Err() != nil {
			break
		}
		rm := m.evaluateAsk(ctx, start, delay, ask, snap, activeJobByChanTime, tracked)
		if rm.State == stateAsked {
			res.PendingCount++
		} else {
			res.ApprovedCount++
		}
		if !rm.Dismissed && len(rm.Airings) > 0 {
			res.AiringSoonCount++
		}
		matches = append(matches, rm)
	}

	slices.SortFunc(matches, compareRequestMatches)

	// Guarded auto-scheduling (only for approved standard asks when auto mode is enabled).
	if m.cfg.AutoRecordRequests == config.AutoRecordReqOnApprove || m.cfg.AutoRecordRequests == config.AutoRecordReqFallback {
		activeAutoJobs := 0
		activeItemKeys := make(map[string]bool, len(tracked))
		for jobID, tj := range tracked {
			if !activeJobIDs[jobID] {
				continue
			}
			if tj.Auto {
				activeAutoJobs++
			}
			if tj.ItemKey != "" {
				activeItemKeys[tj.ItemKey] = true
			}
		}

		for i := range matches {
			if res.AutoScheduled >= m.cfg.AutoRecordMaxPerScan || activeAutoJobs >= m.cfg.AutoRecordMaxPending {
				break
			}
			if ctx.Err() != nil {
				break
			}
			rm := &matches[i]
			if !rm.AutoEligible || rm.Dismissed {
				continue
			}
			for j := range rm.Airings {
				if res.AutoScheduled >= m.cfg.AutoRecordMaxPerScan || activeAutoJobs >= m.cfg.AutoRecordMaxPending {
					break
				}
				arView := &rm.Airings[j]
				if arView.Scheduled || arView.IsFAST || arView.Confidence != "high" {
					continue
				}
				if m.filter.ChannelInCooldown(arView.Channel, m.now()) {
					continue
				}
				key := itemKeyFor(rm.AskID, rm.Kind, arView.SeasonNumber, arView.EpisodeNumber)
				if key == "" || m.state.isSuppressed(key) || activeItemKeys[key] {
					continue
				}
				ar, ok := m.cache.LookupAiring(arView.Ref)
				if !ok || ar.Time <= m.now().Unix() {
					continue
				}
				job, err := m.scheduleAiring(ctx, ar)
				if err != nil {
					m.log.Warn("request auto-schedule failed",
						"ask_id", rm.AskID,
						"title", logSafe(rm.Name),
						"err", logSafe(err.Error()),
					)
					continue
				}
				m.state.trackJob(TrackedRequestJob{
					JobID:       job.ID,
					AskID:       rm.AskID,
					ItemKey:     key,
					AiringRef:   arView.Ref,
					Season:      arView.SeasonNumber,
					Episode:     arView.EpisodeNumber,
					Auto:        true,
					ScheduledAt: start.Unix(),
				})
				activeItemKeys[key] = true
				activeAutoJobs++
				res.AutoScheduled++
				arView.Scheduled = true
				arView.JobID = job.ID
				arView.AutoScheduled = true
				rm.ScheduledCount++
				m.log.Info("auto-scheduled request airing",
					"ask_id", rm.AskID,
					"title", logSafe(rm.Name),
					"job_id", logSafe(job.ID),
					"channel", logSafe(arView.Channel),
				)
				if rm.Kind == "movie" {
					break
				}
			}
		}
	}

	res.Requests = matches
	return m.finishSync(start, res)
}

func (m *Manager) finishSync(start time.Time, res Snapshot) Snapshot {
	res.Running = false
	res.UpdatedAt = m.now().Unix()
	res.DurationMs = m.now().Sub(start).Milliseconds()
	if res.Requests == nil {
		res.Requests = []RequestMatch{}
	}
	m.mu.Lock()
	m.latest = res
	m.mu.Unlock()
	return m.Snapshot()
}

func (m *Manager) evaluateAsk(
	ctx context.Context,
	now time.Time,
	delay time.Duration,
	ask holyarrs.Ask,
	snap channels.Snapshot,
	activeJobByChanTime map[string]string,
	tracked map[string]TrackedRequestJob,
) RequestMatch {
	year := 0
	if ask.Year != nil {
		year = *ask.Year
	}
	titleID := int64(0)
	if ask.TitleID != nil {
		titleID = *ask.TitleID
	}
	stepKind := ""
	stepText := ""
	if ask.Step != nil {
		stepKind = ask.Step.Kind
		stepText = ask.Step.Text
	}
	decidedAt := int64(0)
	if ask.DecidedAt != nil {
		decidedAt = ask.DecidedAt.Unix()
	}

	rm := RequestMatch{
		AskID:             ask.ID,
		Kind:              strings.ToLower(strings.TrimSpace(ask.Kind)),
		Name:              ask.Name,
		Year:              year,
		State:             ask.State,
		StateLabel:        ask.StateLabel,
		TitleID:           titleID,
		SeasonWords:       ask.SeasonWords,
		Seasons:           slices.Clone(ask.Seasons),
		FutureOnly:        ask.FutureOnly,
		FourK:             ask.FourK,
		QualityName:       ask.QualityName,
		AskedBy:           ask.AskedBy.Name,
		AskedAt:           ask.AskedAt.Unix(),
		DecidedAt:         decidedAt,
		HasActiveDownload: ask.HasActiveDownload(),
		StepKind:          stepKind,
		StepText:          stepText,
		Problem:           ask.Problem,
		Dismissed:         m.state.isDismissed(ask.ID),
		Airings:           []RequestAiring{},
	}

	rawAirings, err := m.cache.SearchTitleAirings(ctx, ask.Name, rm.Kind, year)
	if err != nil {
		return rm
	}

	lt := match.LibraryTitle{
		ID:   titleID,
		Kind: rm.Kind,
		Name: ask.Name,
		Year: year,
	}
	matched := match.MatchTitle(now, lt, snap.Jobs, snap.Rules, rawAirings, m.filter)

	ownedEps := make(map[int]bool)
	if rm.Kind == "show" && rm.State == stateApproved && titleID > 0 {
		if eps, err := m.ha.GetTitleEpisodes(ctx, titleID); err == nil {
			for _, ep := range eps {
				for _, sl := range ep.Slots {
					if sl.FileID != nil && !sl.FileMissing && sl.State == "present" {
						ownedEps[ep.Season*10000+ep.Episode] = true
						break
					}
				}
			}
		}
	}

	out := make([]RequestAiring, 0, min(len(matched.Airings), maxAiringsPerAsk))
	for _, ma := range matched.Airings {
		ar, hasFull := m.cache.LookupAiring(ma.Ref)
		if rm.Kind == "show" {
			if ownedEps[ma.SeasonNumber*10000+ma.EpisodeNumber] {
				continue
			}
			if !matchesAskScope(ask, ma.SeasonNumber, ma.EpisodeNumber, ar.OriginalDate) {
				continue
			}
		}
		isFAST := false
		if hasFull {
			isFAST = m.filter.IsFASTSource(ar)
		} else {
			isFAST = m.filter.IsFASTSource(channels.Airing{Source: ma.Source, Channel: ma.Channel})
		}
		est := match.QualityEstimate{Label: ma.QualityLabel}
		if hasFull {
			est = match.EstimateQuality(ar)
		}
		jobID := activeJobByChanTime[chanTimeKey(ma.Channel, ma.Time)]
		scheduled := ma.Scheduled || jobID != ""
		autoSched := false
		if jobID != "" {
			if tj, ok := tracked[jobID]; ok {
				autoSched = tj.Auto
			}
		}
		out = append(out, RequestAiring{
			Ref:           ma.Ref,
			Channel:       ma.Channel,
			SourceBadge:   ma.SourceBadge,
			IsFAST:        isFAST,
			Time:          ma.Time,
			Duration:      ma.Duration,
			Title:         ma.Title,
			EpisodeTitle:  ma.EpisodeTitle,
			SeasonNumber:  ma.SeasonNumber,
			EpisodeNumber: ma.EpisodeNumber,
			QualityLabel:  est.Label,
			BroadcastRes:  est.Resolution,
			Confidence:    ma.Confidence,
			Reason:        ma.Reason,
			Scheduled:     scheduled,
			JobID:         jobID,
			AutoScheduled: autoSched,
		})
	}

	slices.SortFunc(out, func(a, b RequestAiring) int {
		aCool := m.filter.ChannelInCooldown(a.Channel, now)
		bCool := m.filter.ChannelInCooldown(b.Channel, now)
		if aCool != bCool {
			if !aCool {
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
		ah := a.Confidence == "high"
		bh := b.Confidence == "high"
		if ah != bh {
			if ah {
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
		if a.Time < b.Time {
			return -1
		}
		if a.Time > b.Time {
			return 1
		}
		return strings.Compare(a.Channel, b.Channel)
	})
	if len(out) > maxAiringsPerAsk {
		out = out[:maxAiringsPerAsk]
	}

	hasAutoCandidate := false
	for _, a := range out {
		if a.IsFAST {
			rm.FASTCount++
		} else {
			rm.DirectCount++
		}
		if a.Scheduled {
			rm.ScheduledCount++
		} else if !a.IsFAST && a.Confidence == "high" {
			hasAutoCandidate = true
		}
	}
	rm.Airings = out

	if rm.State == stateApproved {
		switch {
		case rm.FourK:
			rm.AutoStatus = status4KManual
		case rm.HasActiveDownload:
			rm.AutoStatus = statusHasDownload
		case rm.StepKind == "not_out":
			// Not released yet; leave ineligible.
		case m.cfg.AutoRecordRequests == config.AutoRecordReqFallback && ask.DecidedAt != nil && now.Sub(*ask.DecidedAt) < delay:
			rm.AutoStatus = statusWaiting
		case !rm.Dismissed && rm.TitleID > 0 && hasAutoCandidate:
			rm.AutoEligible = true
		}
	}
	return rm
}

// RecordRequestAiring schedules a cached airing for askID and tracks it in requests.json.
func (m *Manager) RecordRequestAiring(ctx context.Context, askID int64, ref string) (channels.Job, error) {
	if askID <= 0 || strings.TrimSpace(ref) == "" {
		return channels.Job{}, errors.New("ask_id and ref are required")
	}
	ar, ok := m.cache.LookupAiring(ref)
	if !ok {
		return channels.Job{}, errors.New("airing no longer cached; refresh and try again")
	}
	job, err := m.scheduleAiring(ctx, ar)
	if err != nil {
		return channels.Job{}, err
	}
	kind := "movie"
	if ar.SeasonNumber > 0 || ar.EpisodeNumber > 0 || ar.SeriesID != "" {
		kind = "show"
	}
	key := itemKeyFor(askID, kind, ar.SeasonNumber, ar.EpisodeNumber)
	m.state.trackJob(TrackedRequestJob{
		JobID:       job.ID,
		AskID:       askID,
		ItemKey:     key,
		AiringRef:   ref,
		Season:      ar.SeasonNumber,
		Episode:     ar.EpisodeNumber,
		Auto:        false,
		ScheduledAt: m.now().Unix(),
	})

	m.mu.Lock()
	for i := range m.latest.Requests {
		rm := &m.latest.Requests[i]
		if rm.AskID != askID {
			continue
		}
		for j := range rm.Airings {
			if rm.Airings[j].Ref == ref && !rm.Airings[j].Scheduled {
				rm.Airings[j].Scheduled = true
				rm.Airings[j].JobID = job.ID
				rm.ScheduledCount++
			}
		}
	}
	m.mu.Unlock()
	return job, nil
}

// DismissAsk hides an ask from the Requests tab and prevents auto-scheduling for it.
func (m *Manager) DismissAsk(askID int64) {
	if askID <= 0 {
		return
	}
	m.state.dismiss(askID, m.now().Unix())
	m.mu.Lock()
	count := 0
	for i := range m.latest.Requests {
		if m.latest.Requests[i].AskID == askID {
			m.latest.Requests[i].Dismissed = true
			m.latest.Requests[i].AutoEligible = false
		}
		if !m.latest.Requests[i].Dismissed && len(m.latest.Requests[i].Airings) > 0 {
			count++
		}
	}
	m.latest.AiringSoonCount = count
	m.mu.Unlock()
}

// NoteJobCancelled marks a cancelled Channels DVR job's request item suppressed so it won't re-schedule.
func (m *Manager) NoteJobCancelled(jobID string) {
	if jobID == "" {
		return
	}
	m.state.noteJobCancelled(jobID, m.now().Unix())
	m.mu.Lock()
	for i := range m.latest.Requests {
		rm := &m.latest.Requests[i]
		for j := range rm.Airings {
			if rm.Airings[j].JobID == jobID {
				rm.Airings[j].Scheduled = false
				rm.Airings[j].JobID = ""
				rm.Airings[j].AutoScheduled = false
				if rm.ScheduledCount > 0 {
					rm.ScheduledCount--
				}
			}
		}
	}
	m.mu.Unlock()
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

func matchesAskScope(ask holyarrs.Ask, season, episode int, origAirDate string) bool {
	if len(ask.Seasons) == 0 && len(ask.Episodes) == 0 {
		if ask.FutureOnly && season > 0 && origAirDate != "" && !ask.AskedAt.IsZero() {
			if dt, err := time.Parse("2006-01-02", strings.TrimSpace(origAirDate)); err == nil {
				cutoff := ask.AskedAt.AddDate(0, 0, -1).Truncate(24 * time.Hour)
				if dt.Before(cutoff) {
					return false
				}
			}
		}
		return true
	}
	if season <= 0 {
		return false
	}
	if slices.Contains(ask.Seasons, season) {
		return true
	}
	for _, ep := range ask.Episodes {
		if ep.Season == season && slices.Contains(ep.Episodes, episode) {
			return true
		}
	}
	return false
}

func itemKeyFor(askID int64, kind string, season, episode int) string {
	if askID <= 0 {
		return ""
	}
	if kind == "movie" {
		return fmt.Sprintf("ask:%d", askID)
	}
	if season <= 0 || episode <= 0 {
		return ""
	}
	return fmt.Sprintf("ask:%d:s%de%d", askID, season, episode)
}

func chanTimeKey(channel string, ts int64) string {
	return channel + "|" + strconv.FormatInt(ts, 10)
}

func compareRequestMatches(a, b RequestMatch) int {
	rank := func(r RequestMatch) int {
		has := len(r.Airings) > 0
		switch {
		case r.State == stateAsked && has:
			return 0
		case r.State == stateApproved && has:
			return 1
		case r.State == stateAsked:
			return 2
		default:
			return 3
		}
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		return ra - rb
	}
	if (a.DirectCount > 0) != (b.DirectCount > 0) {
		if a.DirectCount > 0 {
			return -1
		}
		return 1
	}
	if a.AskedAt != b.AskedAt {
		if a.AskedAt > b.AskedAt {
			return -1
		}
		return 1
	}
	return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
}

func logSafe(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
}
