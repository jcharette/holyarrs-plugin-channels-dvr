package importer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
	"holyarrs-plugin-channels-dvr/internal/match"
)

// RecordingView combines a Channels DVR file with its current import status.
type RecordingView struct {
	FileID                 string              `json:"file_id"`
	Title                  string              `json:"title"`
	EpisodeTitle           string              `json:"episode_title,omitempty"`
	Category               string              `json:"category"`
	Season                 int                 `json:"season,omitempty"`
	Episode                int                 `json:"episode,omitempty"`
	Channel                string              `json:"channel"`
	SourceBadge            string              `json:"source_badge"`
	Path                   string              `json:"path"`
	CreatedAt              int64               `json:"created_at"`
	Completed              bool                `json:"completed"`
	Processed              bool                `json:"processed"`
	ComskipCount           int                 `json:"comskip_count"`
	Status                 string              `json:"status"`
	MatchTitleID           int64               `json:"match_title_id,omitempty"`
	MatchName              string              `json:"match_name,omitempty"`
	MatchKind              string              `json:"match_kind,omitempty"`
	Target                 string              `json:"target,omitempty"`
	Error                  string              `json:"error,omitempty"`
	HasLocalFile           bool                `json:"has_local_file"`
	QualityLabel           string              `json:"quality_label,omitempty"`
	FolderGranted          bool                `json:"folder_granted"`
	WatchedDVR             bool                `json:"watched_dvr,omitempty"`
	WatchedLibrary         bool                `json:"watched_library,omitempty"`
	WatchedLibraryExact    bool                `json:"watched_library_exact,omitempty"`
	Favorited              bool                `json:"favorited,omitempty"`
	ImportedAt             int64               `json:"imported_at,omitempty"`
	CleanupEligible        bool                `json:"cleanup_eligible,omitempty"`
	Duration               float64             `json:"duration,omitempty"`
	CommercialDetectSource string              `json:"commercial_detect_source,omitempty"`
	Commercials            []CommercialSegment `json:"commercials,omitempty"`
	CommercialTotalSec     float64             `json:"commercial_total_sec,omitempty"`
	EDL                    string              `json:"edl,omitempty"`
	FFMeta                 string              `json:"ffmeta,omitempty"`
}

// Manager coordinates post-Comskip non-destructive imports, watch sync, and guarded DVR cleanup.
type Manager struct {
	cfg   config.Config
	dvr   *channels.Client
	cache *channels.Cache
	ha    *holyarrs.Client
	state *stateStore
	log   *slog.Logger
	now   func() time.Time

	syncMu         sync.Mutex
	upgradeCheck   func(jobID string) bool
	watchMu        sync.RWMutex
	watchEnabled   bool
	watchedTitles  map[int64]bool
	watchFetchedAt time.Time
}

// SetUpgradeCheck registers a callback that reports whether a Channels DVR
// job ID was scheduled as an upgrade so finished recordings can replace lower-quality files.
func (m *Manager) SetUpgradeCheck(fn func(jobID string) bool) {
	m.upgradeCheck = fn
}

// NewManager constructs an import Manager.
func NewManager(cfg config.Config, dvr *channels.Client, cache *channels.Cache, ha *holyarrs.Client, log *slog.Logger) *Manager {
	if log == nil {
		log = slog.Default()
	}
	return &Manager{
		cfg:           cfg,
		dvr:           dvr,
		cache:         cache,
		ha:            ha,
		state:         newStateStore(cfg.DataDir),
		log:           log,
		now:           time.Now,
		watchedTitles: make(map[int64]bool),
	}
}

// SetNow overrides the clock for deterministic tests.
func (m *Manager) SetNow(fn func() time.Time) {
	if fn != nil {
		m.now = fn
	}
}

// ComskipReady reports whether f has cleared post-processing and the Comskip gate.
func (m *Manager) ComskipReady(f channels.DVRFile, activity map[string]string, firstCompleted time.Time, now time.Time) bool {
	if channels.FileProcessingActive(activity, f.ID) {
		return false
	}
	if !m.cfg.WaitForComskip {
		return true
	}
	if strings.TrimSpace(f.CommercialDetectSource) != "" || len(f.Commercials) > 0 {
		return true
	}
	if firstCompleted.IsZero() {
		return false
	}
	return now.Sub(firstCompleted) >= time.Duration(m.cfg.ComskipTimeoutMin)*time.Minute
}

// Sync inspects finished Channels DVR recordings and auto-imports missing Movie/TV slots.
func (m *Manager) Sync(ctx context.Context) {
	if !m.syncMu.TryLock() {
		return
	}
	defer m.syncMu.Unlock()

	snap := m.cache.Snapshot()
	now := m.now()

	for _, f := range snap.Files {
		if ctx.Err() != nil {
			return
		}
		if f.ID == "" || !f.Completed || f.Deleted || f.Corrupted {
			continue
		}
		rec, exists := m.state.get(f.ID)
		if exists && isTerminalStatus(rec.Status) {
			continue
		}
		rec.FileID = f.ID
		rec.UpdatedAt = now
		if rec.FirstCompletedAt.IsZero() {
			rec.FirstCompletedAt = now
		}

		cat := match.AiringCategory(f.Airing)
		if cat == "sports" {
			rec.Status = StatusSkippedSports
			m.state.put(rec)
			continue
		}

		if !m.ComskipReady(f, snap.DVR.Activity, rec.FirstCompletedAt, now) {
			rec.Status = StatusWaitingComskip
			rec.Error = ""
			m.state.put(rec)
			continue
		}

		if m.cfg.DVRFolder == "" {
			rec.Status = StatusReady
			rec.Error = "Grant the dvr folder in Plugins settings to enable importing"
			m.state.put(rec)
			continue
		}

		fullPath, _, err := SafeFilePath(m.cfg.DVRFolder, f.Path)
		if err != nil {
			rec.Status = StatusFailed
			rec.Error = err.Error()
			m.state.put(rec)
			continue
		}

		matched, slotID, hasFile, matchErr := m.findLibraryMatch(ctx, f, cat)
		if matchErr != nil {
			rec.Status = StatusNeedsMatch
			rec.Error = matchErr.Error()
			m.state.put(rec)
			continue
		}

		rec.TitleID = matched.ID
		rec.TitleName = matched.Name
		rec.TitleKind = matched.Kind
		rec.Season = f.Airing.SeasonNumber
		rec.Episode = f.Airing.EpisodeNumber
		rec.SlotID = slotID

		replace := false
		if hasFile {
			if f.JobID != "" && m.upgradeCheck != nil && m.upgradeCheck(f.JobID) {
				if !m.cfg.AutoImportEnabled {
					rec.Status = StatusReady
					rec.Error = "Upgrade ready to replace existing copy"
					m.state.put(rec)
					continue
				}
				if match.IsFASTSource(f.Airing) {
					rec.Status = StatusSkippedExisting
					rec.Error = "FAST broadcast refused as upgrade replacement"
					m.state.put(rec)
					continue
				}
				okUpgrade, reason := m.verifyUpgradeSafe(ctx, matched, f)
				if !okUpgrade {
					rec.Status = StatusSkippedExisting
					rec.Error = reason
					m.state.put(rec)
					continue
				}
				replace = true
			} else {
				rec.Status = StatusSkippedExisting
				rec.Error = ""
				m.state.put(rec)
				continue
			}
		}

		if !m.cfg.AutoImportEnabled {
			rec.Status = StatusReady
			rec.Error = ""
			m.state.put(rec)
			continue
		}

		item := buildImportItem(fullPath, matched, slotID, f.Airing.SeasonNumber, f.Airing.EpisodeNumber, replace)
		res, err := m.ha.ManualImport(ctx, []holyarrs.ManualImportItem{item})
		if err != nil {
			rec.Status = StatusFailed
			rec.Error = err.Error()
			m.state.put(rec)
			continue
		}
		if len(res.Results) > 0 && res.Results[0].Outcome == "placed" {
			rec.Status = StatusImported
			rec.ImportedAt = now
			rec.Target = res.Results[0].Target
			rec.Error = ""
			m.log.Info("auto-imported recording", "file_id", logSafe(f.ID), "title", logSafe(matched.Name), "target", logSafe(rec.Target))
			m.firePostImportWebhook(ctx, f, rec, fullPath)
		} else {
			rec.Status = StatusFailed
			if len(res.Results) > 0 && res.Results[0].Error != "" {
				rec.Error = res.Results[0].Error
			} else {
				rec.Error = "manual-import did not place the file"
			}
		}
		m.state.put(rec)
	}

	m.syncWatchedAndCleanup(ctx, snap, now)
}

// ManualTrigger runs an owner-initiated hardlink/copy import for fileID.
func (m *Manager) ManualTrigger(ctx context.Context, fileID string, titleID int64, season, episode int, replace bool) (Record, error) {
	if strings.TrimSpace(fileID) == "" {
		return Record{}, errors.New("file_id is required")
	}
	if m.cfg.DVRFolder == "" {
		return Record{}, errors.New("grant the dvr folder in Plugins settings first")
	}
	var target *channels.DVRFile
	for _, f := range m.cache.Snapshot().Files {
		if f.ID == fileID {
			cp := f
			target = &cp
			break
		}
	}
	if target == nil {
		return Record{}, errors.New("recording not found in Channels DVR")
	}
	if target.Deleted || target.Corrupted {
		return Record{}, errors.New("recording is deleted or corrupted")
	}
	fullPath, _, err := SafeFilePath(m.cfg.DVRFolder, target.Path)
	if err != nil {
		return Record{}, err
	}

	rec, _ := m.state.get(fileID)
	rec.FileID = fileID
	rec.UpdatedAt = m.now()

	var matched holyarrs.TitleSummary
	var slotID int64
	if titleID > 0 {
		matched, err = m.ha.GetTitle(ctx, titleID)
		if err != nil {
			return Record{}, err
		}
		if season <= 0 {
			season = target.Airing.SeasonNumber
		}
		if episode <= 0 {
			episode = target.Airing.EpisodeNumber
		}
		if matched.Kind == "movie" {
			slotID = m.movieMainSlot(ctx, matched.ID)
		} else if season > 0 && episode > 0 {
			slotID, _ = m.episodeSlot(ctx, matched.ID, season, episode)
		}
	} else {
		cat := match.AiringCategory(target.Airing)
		matched, slotID, _, err = m.findLibraryMatch(ctx, *target, cat)
		if err != nil {
			return Record{}, err
		}
		season = target.Airing.SeasonNumber
		episode = target.Airing.EpisodeNumber
	}

	item := buildImportItem(fullPath, matched, slotID, season, episode, replace)
	resp, err := m.ha.ManualImport(ctx, []holyarrs.ManualImportItem{item})
	if err != nil {
		rec.Status = StatusFailed
		rec.Error = err.Error()
		m.state.put(rec)
		return rec, err
	}
	if len(resp.Results) > 0 && resp.Results[0].Outcome == "placed" {
		rec.Status = StatusImported
		rec.ImportedAt = m.now()
		rec.TitleID = matched.ID
		rec.TitleName = matched.Name
		rec.TitleKind = matched.Kind
		rec.Season = season
		rec.Episode = episode
		rec.SlotID = slotID
		rec.Target = resp.Results[0].Target
		rec.Error = ""
		m.state.put(rec)
		m.firePostImportWebhook(ctx, *target, rec, fullPath)
		return rec, nil
	}
	msg := "import did not place the file"
	if len(resp.Results) > 0 && resp.Results[0].Error != "" {
		msg = resp.Results[0].Error
	}
	rec.Status = StatusFailed
	rec.Error = msg
	m.state.put(rec)
	return rec, errors.New(msg)
}

// Dismiss marks a recording dismissed so auto-import skips it.
func (m *Manager) Dismiss(fileID string) {
	rec, _ := m.state.get(fileID)
	rec.FileID = fileID
	rec.Status = StatusDismissed
	rec.UpdatedAt = m.now()
	m.state.put(rec)
}

// WebhookConfigured reports whether a post-import commercial webhook URL is set.
func (m *Manager) WebhookConfigured() bool {
	return m.cfg.PostImportWebhookURL != ""
}

// RedetectCommercials triggers Channels DVR commercial detection for fileID.
func (m *Manager) RedetectCommercials(ctx context.Context, fileID string) error {
	if strings.TrimSpace(fileID) == "" {
		return errors.New("file_id is required")
	}
	if m.dvr == nil {
		return errors.New("channels dvr client unavailable")
	}
	return m.dvr.RedetectCommercials(ctx, fileID)
}

// SendWebhook manually dispatches the post-import commercial webhook for fileID.
func (m *Manager) SendWebhook(ctx context.Context, fileID string) error {
	if m.cfg.PostImportWebhookURL == "" {
		return errors.New("post_import_webhook_url is not configured")
	}
	if strings.TrimSpace(fileID) == "" {
		return errors.New("file_id is required")
	}
	var target *channels.DVRFile
	for _, f := range m.cache.Snapshot().Files {
		if f.ID == fileID {
			cp := f
			target = &cp
			break
		}
	}
	if target == nil {
		return errors.New("recording not found in Channels DVR")
	}
	rec, _ := m.state.get(fileID)
	srcPath := target.Path
	if m.cfg.DVRFolder != "" {
		if full, _, err := SafeFilePath(m.cfg.DVRFolder, target.Path); err == nil {
			srcPath = full
		}
	}
	return sendWebhook(ctx, m.cfg.PostImportWebhookURL, buildWebhookPayload(*target, rec, srcPath))
}

func (m *Manager) firePostImportWebhook(ctx context.Context, f channels.DVRFile, rec Record, fullPath string) {
	if m.cfg.PostImportWebhookURL == "" {
		return
	}
	if err := sendWebhook(ctx, m.cfg.PostImportWebhookURL, buildWebhookPayload(f, rec, fullPath)); err != nil {
		m.log.Warn("post-import webhook failed", "file_id", logSafe(f.ID), "err", logSafe(err.Error()))
		return
	}
	m.log.Info("sent post-import webhook", "file_id", logSafe(f.ID), "title", logSafe(rec.TitleName))
}

func buildWebhookPayload(f channels.DVRFile, rec Record, sourcePath string) WebhookPayload {
	segs := ParseCommercials(f.Commercials)
	title := f.Airing.Title
	if rec.TitleName != "" {
		title = rec.TitleName
	}
	return WebhookPayload{
		Event:                  "recording.imported",
		FileID:                 f.ID,
		Title:                  title,
		TitleID:                rec.TitleID,
		Kind:                   rec.TitleKind,
		Season:                 f.Airing.SeasonNumber,
		Episode:                f.Airing.EpisodeNumber,
		SourcePath:             sourcePath,
		TargetPath:             rec.Target,
		DurationSec:            f.Duration,
		CommercialDetectSource: f.CommercialDetectSource,
		Commercials:            segs,
		EDL:                    FormatEDL(segs),
		FFMeta:                 FormatFFMeta(title, f.Duration, segs),
	}
}

// CleanupMeta returns current cleanup/watch-sync configuration and HolyArrs watch-history state.
func (m *Manager) CleanupMeta() (mode string, days int, syncWatched bool, watchEnabled bool) {
	m.watchMu.RLock()
	watchEnabled = m.watchEnabled
	m.watchMu.RUnlock()
	return m.cfg.AutoCleanupMode, m.cfg.AutoCleanupAfterDays, m.cfg.SyncWatchedToDVR, watchEnabled
}

// DeleteFromDVR moves a recording to Channels DVR's trash (never empties trash).
func (m *Manager) DeleteFromDVR(ctx context.Context, fileID string) error {
	if strings.TrimSpace(fileID) == "" {
		return errors.New("file_id is required")
	}
	if m.dvr == nil {
		return errors.New("channels dvr client unavailable")
	}
	if err := m.dvr.DeleteFile(ctx, fileID); err != nil {
		return err
	}
	if rec, ok := m.state.get(fileID); ok {
		rec.CleanedUpAt = m.now()
		rec.UpdatedAt = m.now()
		m.state.put(rec)
	}
	return nil
}

// SetWatchedDVR toggles a recording's watched state on Channels DVR.
func (m *Manager) SetWatchedDVR(ctx context.Context, fileID string, watched bool) error {
	if strings.TrimSpace(fileID) == "" {
		return errors.New("file_id is required")
	}
	if m.dvr == nil {
		return errors.New("channels dvr client unavailable")
	}
	if watched {
		return m.dvr.MarkFileWatched(ctx, fileID)
	}
	return m.dvr.MarkFileUnwatched(ctx, fileID)
}

func (m *Manager) refreshWatched(ctx context.Context, now time.Time) {
	m.watchMu.RLock()
	fresh := !m.watchFetchedAt.IsZero() && now.Sub(m.watchFetchedAt) < 5*time.Minute
	m.watchMu.RUnlock()
	if fresh || m.ha == nil {
		return
	}
	aw, err := m.ha.WatchedByAnyone(ctx)
	if err != nil {
		m.log.Debug("watched-by-anyone fetch failed", "err", logSafe(err.Error()))
		return
	}
	titles := make(map[int64]bool, len(aw.Titles))
	for _, id := range aw.Titles {
		titles[id] = true
	}
	m.watchMu.Lock()
	m.watchEnabled = aw.Enabled
	m.watchedTitles = titles
	m.watchFetchedAt = now
	m.watchMu.Unlock()
}

func (m *Manager) syncWatchedAndCleanup(ctx context.Context, snap channels.Snapshot, now time.Time) {
	m.refreshWatched(ctx, now)

	m.watchMu.RLock()
	watchOn := m.watchEnabled
	watchedMap := m.watchedTitles
	m.watchMu.RUnlock()

	if m.dvr == nil {
		return
	}

	const maxCleanupsPerSync = 10
	cleanups := 0
	retention := time.Duration(m.cfg.AutoCleanupAfterDays) * 24 * time.Hour

	for _, f := range snap.Files {
		if ctx.Err() != nil {
			return
		}
		if f.ID == "" || f.Deleted || !f.Completed {
			continue
		}
		rec, ok := m.state.get(f.ID)
		if !ok || rec.TitleID <= 0 {
			continue
		}

		// Watch-status sync: movies only (HolyArrs watched-by-anyone is title-level, not episode-level).
		watchedLibExact := rec.TitleKind == "movie" && watchOn && watchedMap[rec.TitleID]
		dvrWatched := f.Watched
		if m.cfg.SyncWatchedToDVR && watchedLibExact && !dvrWatched {
			if err := m.dvr.MarkFileWatched(ctx, f.ID); err != nil {
				m.log.Warn("watch sync to DVR failed", "file_id", logSafe(f.ID), "err", logSafe(err.Error()))
			} else {
				dvrWatched = true
				m.log.Info("synced watched status to DVR", "file_id", logSafe(f.ID), "title", logSafe(rec.TitleName))
			}
		}

		// Guarded auto-cleanup: only verified-imported, non-favorited recordings past retention.
		if m.cfg.AutoCleanupMode == config.AutoCleanupOff || cleanups >= maxCleanupsPerSync {
			continue
		}
		if f.Favorited || rec.Status != StatusImported || !rec.CleanedUpAt.IsZero() {
			continue
		}
		impAt := rec.ImportedAt
		if impAt.IsZero() {
			impAt = rec.UpdatedAt
		}
		if impAt.IsZero() || now.Sub(impAt) < retention {
			continue
		}
		if m.cfg.AutoCleanupMode == config.AutoCleanupImportedAndWatched && !dvrWatched && !watchedLibExact {
			continue
		}
		if !m.verifyLibraryHasFile(ctx, rec) {
			m.log.Debug("skipping DVR cleanup; library copy not verified present", "file_id", logSafe(f.ID), "title", logSafe(rec.TitleName))
			continue
		}
		if err := m.dvr.DeleteFile(ctx, f.ID); err != nil {
			m.log.Warn("DVR auto-cleanup failed", "file_id", logSafe(f.ID), "err", logSafe(err.Error()))
			continue
		}
		rec.CleanedUpAt = now
		rec.UpdatedAt = now
		m.state.put(rec)
		cleanups++
		m.log.Info("moved imported recording to DVR trash", "file_id", logSafe(f.ID), "title", logSafe(rec.TitleName))
	}
}

func (m *Manager) verifyLibraryHasFile(ctx context.Context, rec Record) bool {
	if rec.TitleID <= 0 {
		return false
	}
	if strings.ToLower(rec.TitleKind) == "movie" {
		copies, err := m.ha.GetTitleCopies(ctx, rec.TitleID)
		if err != nil {
			return false
		}
		for _, cf := range copies.Files {
			if cf.State == "present" {
				return true
			}
		}
		return false
	}
	if rec.Season <= 0 || rec.Episode <= 0 {
		return false
	}
	eps, err := m.ha.GetTitleEpisodes(ctx, rec.TitleID)
	if err != nil {
		return false
	}
	for _, ep := range eps {
		if ep.Season == rec.Season && ep.Episode == rec.Episode {
			for _, sl := range ep.Slots {
				if sl.FileID != nil && !sl.FileMissing {
					return true
				}
			}
			return false
		}
	}
	return false
}

// List returns Recordings inbox entries sorted newest first.
func (m *Manager) List() []RecordingView {
	files := m.cache.Snapshot().Files
	now := m.now()
	retention := time.Duration(m.cfg.AutoCleanupAfterDays) * 24 * time.Hour
	m.watchMu.RLock()
	watchOn := m.watchEnabled
	watchedMap := m.watchedTitles
	m.watchMu.RUnlock()

	out := make([]RecordingView, 0, len(files))
	for _, f := range files {
		if f.Deleted {
			continue
		}
		cat := match.AiringCategory(f.Airing)
		rec, ok := m.state.get(f.ID)
		status := StatusWaitingComskip
		if ok {
			status = rec.Status
		} else if cat == "sports" {
			status = StatusSkippedSports
		} else if !f.Completed {
			status = "recording"
		} else if m.cfg.DVRFolder == "" {
			status = StatusReady
		}

		localOK := false
		if m.cfg.DVRFolder != "" && f.Completed {
			_, _, err := SafeFilePath(m.cfg.DVRFolder, f.Path)
			localOK = err == nil
		}
		watchedLib := ok && watchOn && rec.TitleID > 0 && watchedMap[rec.TitleID]
		watchedLibExact := watchedLib && rec.TitleKind == "movie"
		impAt := rec.ImportedAt
		if impAt.IsZero() && rec.Status == StatusImported {
			impAt = rec.UpdatedAt
		}
		var impUnix int64
		if !impAt.IsZero() {
			impUnix = impAt.Unix()
		}
		cleanupElig := ok && rec.Status == StatusImported && !f.Favorited && f.Completed && !impAt.IsZero() && now.Sub(impAt) >= retention &&
			(m.cfg.AutoCleanupMode != config.AutoCleanupImportedAndWatched || f.Watched || watchedLibExact)

		ch := f.Airing.Channel
		segs := ParseCommercials(f.Commercials)
		out = append(out, RecordingView{
			FileID:                 f.ID,
			Title:                  f.Airing.Title,
			EpisodeTitle:           f.Airing.EpisodeTitle,
			Category:               cat,
			Season:                 f.Airing.SeasonNumber,
			Episode:                f.Airing.EpisodeNumber,
			Channel:                ch,
			SourceBadge:            match.SourceBadge(f.Airing),
			Path:                   f.Path,
			CreatedAt:              f.CreatedAt,
			Completed:              f.Completed,
			Processed:              f.Processed,
			ComskipCount:           len(segs),
			Status:                 status,
			MatchTitleID:           rec.TitleID,
			MatchName:              rec.TitleName,
			MatchKind:              rec.TitleKind,
			Target:                 rec.Target,
			Error:                  rec.Error,
			HasLocalFile:           localOK,
			QualityLabel:           match.EstimateQuality(f.Airing).Label,
			FolderGranted:          m.cfg.DVRFolder != "",
			WatchedDVR:             f.Watched,
			WatchedLibrary:         watchedLib,
			WatchedLibraryExact:    watchedLibExact,
			Favorited:              f.Favorited,
			ImportedAt:             impUnix,
			CleanupEligible:        cleanupElig,
			Duration:               f.Duration,
			CommercialDetectSource: f.CommercialDetectSource,
			Commercials:            segs,
			CommercialTotalSec:     TotalCommercialSec(segs),
			EDL:                    FormatEDL(segs),
			FFMeta:                 FormatFFMeta(f.Airing.Title, f.Duration, segs),
		})
	}
	slices.SortFunc(out, func(a, b RecordingView) int {
		if a.CreatedAt > b.CreatedAt {
			return -1
		}
		if a.CreatedAt < b.CreatedAt {
			return 1
		}
		return strings.Compare(b.FileID, a.FileID)
	})
	return out
}

func (m *Manager) findLibraryMatch(ctx context.Context, f channels.DVRFile, cat string) (holyarrs.TitleSummary, int64, bool, error) {
	if cat != "movie" && cat != "show" {
		return holyarrs.TitleSummary{}, 0, false, errors.New("unsupported recording category")
	}
	cleanName := match.NormalizeTitle(f.Airing.Title)
	if cleanName == "" {
		return holyarrs.TitleSummary{}, 0, false, errors.New("recording has no title")
	}
	candidates, err := m.ha.SearchLibrary(ctx, f.Airing.Title)
	if err != nil {
		return holyarrs.TitleSummary{}, 0, false, err
	}
	yr := match.AiringYear(f.Airing)
	matches := make([]holyarrs.TitleSummary, 0, 2)
	for _, c := range candidates {
		if strings.ToLower(c.Kind) != cat {
			continue
		}
		cn := match.NormalizeTitle(c.Name)
		if cn == cleanName {
			if cat == "movie" && yr > 0 && c.Year > 0 && c.Year != yr {
				continue
			}
			matches = append(matches, c)
			continue
		}
		if cat == "movie" && yr > 0 && c.Year == yr {
			if idx := strings.IndexByte(f.Airing.Title, ':'); idx > 0 && match.NormalizeTitle(f.Airing.Title[:idx]) == cn {
				matches = append(matches, c)
			}
		}
	}
	if len(matches) == 0 {
		return holyarrs.TitleSummary{}, 0, false, errors.New("no matching title in Library")
	}
	if len(matches) > 1 {
		return holyarrs.TitleSummary{}, 0, false, fmt.Errorf("ambiguous: %d matching titles in Library", len(matches))
	}
	picked := matches[0]
	if cat == "movie" {
		copies, err := m.ha.GetTitleCopies(ctx, picked.ID)
		if err != nil {
			return holyarrs.TitleSummary{}, 0, false, err
		}
		hasFile := false
		for _, cf := range copies.Files {
			if cf.State == "present" {
				hasFile = true
				break
			}
		}
		var slotID int64
		for _, v := range copies.Versions {
			if v.IsMain && v.SlotID > 0 {
				slotID = v.SlotID
				break
			}
		}
		if slotID == 0 && len(copies.Versions) > 0 {
			slotID = copies.Versions[0].SlotID
		}
		return picked, slotID, hasFile, nil
	}

	if f.Airing.SeasonNumber <= 0 || f.Airing.EpisodeNumber <= 0 {
		return holyarrs.TitleSummary{}, 0, false, errors.New("missing season/episode number")
	}
	slotID, hasFile := m.episodeSlot(ctx, picked.ID, f.Airing.SeasonNumber, f.Airing.EpisodeNumber)
	if slotID == 0 {
		return holyarrs.TitleSummary{}, 0, false, errors.New("episode not found in Library")
	}
	return picked, slotID, hasFile, nil
}

func (m *Manager) verifyUpgradeSafe(ctx context.Context, matched holyarrs.TitleSummary, f channels.DVRFile) (bool, string) {
	est := match.EstimateQuality(f.Airing)
	if strings.ToLower(matched.Kind) == "movie" {
		copies, err := m.ha.GetTitleCopies(ctx, matched.ID)
		if err != nil {
			return false, "could not verify existing copy: " + err.Error()
		}
		var best *holyarrs.CopyFile
		for i := range copies.Files {
			cf := &copies.Files[i]
			if cf.State != "present" {
				continue
			}
			if best == nil || cf.Quality.Resolution >= best.Quality.Resolution {
				best = cf
			}
		}
		if best == nil {
			return true, ""
		}
		if best.Protected {
			return false, "existing copy is protected"
		}
		if !match.LikelyUpgrade(best.Quality.Resolution, best.Quality.Source, est) {
			return false, "broadcast does not beat existing copy"
		}
		return true, ""
	}
	eps, err := m.ha.GetTitleEpisodesWithFiles(ctx, matched.ID)
	if err != nil {
		return false, "could not verify existing episode copy: " + err.Error()
	}
	for _, ep := range eps {
		if ep.Season == f.Airing.SeasonNumber && ep.Episode == f.Airing.EpisodeNumber {
			if len(ep.Slots) == 0 || ep.Slots[0].File == nil {
				return true, ""
			}
			sl := ep.Slots[0]
			if sl.GoodEnough || sl.File.Protected {
				return false, "existing episode copy is protected or marked good enough"
			}
			if !match.LikelyUpgrade(sl.File.Quality.Resolution, sl.File.Quality.Source, est) {
				return false, "broadcast does not beat existing episode copy"
			}
			return true, ""
		}
	}
	return false, "episode not found while verifying upgrade"
}

func (m *Manager) movieMainSlot(ctx context.Context, titleID int64) int64 {
	copies, err := m.ha.GetTitleCopies(ctx, titleID)
	if err != nil {
		return 0
	}
	for _, v := range copies.Versions {
		if v.IsMain && v.SlotID > 0 {
			return v.SlotID
		}
	}
	if len(copies.Versions) > 0 {
		return copies.Versions[0].SlotID
	}
	return 0
}

func (m *Manager) episodeSlot(ctx context.Context, titleID int64, season, episode int) (int64, bool) {
	eps, err := m.ha.GetTitleEpisodes(ctx, titleID)
	if err != nil {
		return 0, false
	}
	for _, ep := range eps {
		if ep.Season == season && ep.Episode == episode {
			if len(ep.Slots) == 0 {
				return 0, false
			}
			sl := ep.Slots[0]
			hasFile := sl.FileID != nil && !sl.FileMissing
			return sl.ID, hasFile
		}
	}
	return 0, false
}

func buildImportItem(fullPath string, title holyarrs.TitleSummary, slotID int64, season, episode int, replace bool) holyarrs.ManualImportItem {
	it := holyarrs.ManualImportItem{
		Path:    fullPath,
		SlotID:  slotID,
		Mode:    "copy", // HolyArrs attempts hardlink first, falling back to copy; never moves.
		Replace: replace,
	}
	if slotID == 0 {
		it.TitleID = title.ID
		if title.Kind == "show" && season > 0 && episode > 0 {
			s, e := season, episode
			it.Season = &s
			it.Episode = &e
		}
	}
	return it
}

func isTerminalStatus(st string) bool {
	return st == StatusImported || st == StatusDismissed || st == StatusSkippedSports
}

func logSafe(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
}
