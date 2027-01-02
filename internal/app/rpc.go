package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
	"holyarrs-plugin-channels-dvr/internal/importer"
	"holyarrs-plugin-channels-dvr/internal/match"
	"holyarrs-plugin-channels-dvr/internal/reqwatch"
	"holyarrs-plugin-channels-dvr/internal/scanner"
)

var (
	callbackRe = regexp.MustCompile(`^[a-zA-Z0-9_]{1,32}$`)
	b64SafeRe  = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
)

type dashboardJob struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	EventTitle   string `json:"event_title,omitempty"`
	EpisodeTitle string `json:"episode_title,omitempty"`
	Channel      string `json:"channel"`
	Time         int64  `json:"time"`
	Duration     int64  `json:"duration"`
	RuleID       string `json:"rule_id,omitempty"`
	Category     string `json:"category"`
	SourceBadge  string `json:"source_badge"`
	Skipped      bool   `json:"skipped,omitempty"`
	Failed       bool   `json:"failed,omitempty"`
	Dead         bool   `json:"dead,omitempty"`
}

type dashboardRule struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	NumJobs  int    `json:"num_jobs"`
	Priority int    `json:"priority"`
	Paused   bool   `json:"paused"`
	KeepNum  int    `json:"keep_num"`
}

type dashboardResponse struct {
	OK          bool            `json:"ok"`
	Connected   bool            `json:"connected"`
	Error       string          `json:"error,omitempty"`
	Version     string          `json:"version,omitempty"`
	ChannelsURL string          `json:"channels_url"`
	IsOwner     bool            `json:"is_owner"`
	UpdatedAt   int64           `json:"updated_at"`
	Stats       map[string]int  `json:"stats"`
	Jobs        []dashboardJob  `json:"jobs"`
	Rules       []dashboardRule `json:"rules"`
}

type searchResponse struct {
	OK      bool                  `json:"ok"`
	Error   string                `json:"error,omitempty"`
	Query   string                `json:"query"`
	Airings []match.MatchedAiring `json:"airings"`
}

type titleResponse struct {
	OK          bool   `json:"ok"`
	Error       string `json:"error,omitempty"`
	IsOwner     bool   `json:"is_owner"`
	ChannelsURL string `json:"channels_url"`
	match.MatchResult
}

type activityResponse struct {
	OK      bool            `json:"ok"`
	Entries []ActivityEntry `json:"entries"`
}

type actionResponse struct {
	OK      bool   `json:"ok"`
	Action  string `json:"action"`
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (a *App) handleRPC(ctx context.Context, path string, viewer *holyarrs.Viewer) (holyarrs.FeedAnswer, bool) {
	if !strings.HasPrefix(path, "rpc/") || !strings.HasSuffix(path, ".js") {
		return holyarrs.FeedAnswer{}, false
	}
	trimmed := strings.TrimSuffix(strings.TrimPrefix(path, "rpc/"), ".js")
	parts := strings.Split(trimmed, "/")
	if len(parts) < 2 {
		return holyarrs.FeedAnswer{Status: 400}, true
	}
	cb := parts[len(parts)-1]
	if !callbackRe.MatchString(cb) {
		return holyarrs.FeedAnswer{Status: 400}, true
	}

	if viewer == nil || !viewer.Owner {
		return jsonpAnswer(cb, map[string]any{
			"ok":       false,
			"is_owner": false,
			"error":    "owner permission required",
		}), true
	}

	var payload any
	switch parts[0] {
	case "dashboard":
		if len(parts) != 2 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcDashboard(ctx, viewer)
	case "recordings":
		if len(parts) != 2 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcRecordings(ctx, viewer)
	case "opportunities":
		if len(parts) != 2 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcOpportunities(viewer)
	case "requests":
		if len(parts) != 2 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcRequests(viewer)
	case "activity":
		if len(parts) != 2 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = activityResponse{OK: true, Entries: a.activity.list()}
	case "libsearch":
		if len(parts) != 3 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcLibSearch(ctx, parts[1])
	case "search":
		if len(parts) != 3 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcSearch(ctx, parts[1])
	case "title":
		if len(parts) != 4 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcTitle(ctx, parts[1], parts[2], viewer)
	case "act":
		if len(parts) != 5 {
			return holyarrs.FeedAnswer{Status: 400}, true
		}
		payload = a.rpcAction(ctx, parts[1], parts[2], parts[3], viewer)
	default:
		return holyarrs.FeedAnswer{Status: 404}, true
	}

	return jsonpAnswer(cb, payload), true
}

func (a *App) rpcDashboard(ctx context.Context, viewer *holyarrs.Viewer) dashboardResponse {
	snap := a.cache.Snapshot()
	if snap.UpdatedAt.IsZero() {
		snap = a.cache.Refresh(ctx)
		a.updateHomeWidget(ctx, snap)
	}
	nowSec := a.now().Unix()
	jobs := make([]dashboardJob, 0, len(snap.Jobs))
	for _, j := range snap.Jobs {
		if j.Time+j.Duration < nowSec {
			continue
		}
		ch := j.Airing.Channel
		if ch == "" && len(j.Channels) > 0 {
			ch = j.Channels[0]
		}
		name := j.Airing.Title
		if name == "" {
			name = j.Name
		}
		jobs = append(jobs, dashboardJob{
			ID:           j.ID,
			Name:         name,
			EventTitle:   j.Airing.EventTitle,
			EpisodeTitle: j.Airing.EpisodeTitle,
			Channel:      ch,
			Time:         j.Time,
			Duration:     j.Duration,
			RuleID:       j.RuleID,
			Category:     match.AiringCategory(j.Airing),
			SourceBadge:  a.filter.SourceBadge(j.Airing),
			Skipped:      j.Skipped,
			Failed:       j.Failed,
			Dead:         j.Dead,
		})
	}
	slices.SortFunc(jobs, func(x, y dashboardJob) int {
		if x.Time < y.Time {
			return -1
		}
		if x.Time > y.Time {
			return 1
		}
		return strings.Compare(x.ID, y.ID)
	})

	rules := make([]dashboardRule, 0, len(snap.Rules))
	for _, r := range snap.Rules {
		rules = append(rules, dashboardRule{
			ID:       r.ID,
			Name:     r.Name,
			NumJobs:  r.NumJobs,
			Priority: r.Priority,
			Paused:   r.Paused,
			KeepNum:  r.KeepNum,
		})
	}
	slices.SortFunc(rules, func(x, y dashboardRule) int {
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})

	return dashboardResponse{
		OK:          true,
		Connected:   snap.Connected,
		Error:       snap.Error,
		Version:     snap.Status.Version,
		ChannelsURL: a.cfg.ChannelsURL,
		IsOwner:     viewer != nil && viewer.Owner,
		UpdatedAt:   snap.UpdatedAt.Unix(),
		Stats: map[string]int{
			"jobs":    len(jobs),
			"rules":   len(rules),
			"lineups": len(snap.Lineups),
			"files":   snap.DVR.Stats.Files,
		},
		Jobs:  jobs,
		Rules: rules,
	}
}

func (a *App) rpcSearch(ctx context.Context, encQuery string) searchResponse {
	var in struct {
		Q string `json:"q"`
	}
	if err := decodeB64JSON(encQuery, &in); err != nil {
		return searchResponse{OK: false, Error: "invalid search query", Airings: []match.MatchedAiring{}}
	}
	q := strings.TrimSpace(in.Q)
	if q == "" {
		return searchResponse{OK: true, Query: "", Airings: []match.MatchedAiring{}}
	}
	searchCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	raw, err := a.cache.SearchAirings(searchCtx, q)
	if err != nil {
		return searchResponse{OK: false, Query: q, Error: err.Error(), Airings: []match.MatchedAiring{}}
	}
	snap := a.cache.Snapshot()
	scheduled := make(map[string]bool, len(snap.Jobs))
	for _, j := range snap.Jobs {
		if j.Skipped || j.Failed || j.Dead {
			continue
		}
		scheduled[j.Airing.Channel+"|"+strconv.FormatInt(j.Airing.Time, 10)] = true
	}

	nowSec := a.now().Unix()
	qLower := strings.ToLower(q)
	type scoredAiring struct {
		ma         match.MatchedAiring
		titleMatch bool
		score      float64
	}
	cands := make([]scoredAiring, 0, len(raw))
	for _, ar := range raw {
		if ar.Time+ar.Duration < nowSec {
			continue
		}
		if a.filter.Excluded(ar) {
			continue
		}
		if isPlaceholderTitle(ar.Title) {
			continue
		}
		tm := strings.Contains(strings.ToLower(ar.Title), qLower) ||
			strings.Contains(strings.ToLower(ar.EventTitle), qLower) ||
			strings.Contains(strings.ToLower(ar.EpisodeTitle), qLower)
		cands = append(cands, scoredAiring{
			ma: match.MatchedAiring{
				Ref:           channels.AiringRef(ar),
				Source:        ar.Source,
				SourceBadge:   a.filter.SourceBadge(ar),
				Channel:       ar.Channel,
				Time:          ar.Time,
				Duration:      ar.Duration,
				Title:         ar.Title,
				EventTitle:    ar.EventTitle,
				EpisodeTitle:  ar.EpisodeTitle,
				SeriesID:      ar.SeriesID,
				ProgramID:     ar.ProgramID,
				SeasonNumber:  ar.SeasonNumber,
				EpisodeNumber: ar.EpisodeNumber,
				ReleaseYear:   match.AiringYear(ar),
				Category:      match.AiringCategory(ar),
				Confidence:    "high",
				Scheduled:     scheduled[ar.Channel+"|"+strconv.FormatInt(ar.Time, 10)],
				QualityLabel:  match.EstimateQuality(ar).Label,
			},
			titleMatch: tm,
			score:      ar.SearchScore,
		})
	}
	slices.SortFunc(cands, func(x, y scoredAiring) int {
		if x.titleMatch != y.titleMatch {
			if x.titleMatch {
				return -1
			}
			return 1
		}
		if x.score != y.score && (x.score > 0 || y.score > 0) {
			if x.score > y.score {
				return -1
			}
			return 1
		}
		if x.ma.Time < y.ma.Time {
			return -1
		}
		if x.ma.Time > y.ma.Time {
			return 1
		}
		return strings.Compare(x.ma.Channel, y.ma.Channel)
	})
	limit := min(40, len(cands))
	out := make([]match.MatchedAiring, limit)
	for i := 0; i < limit; i++ {
		out[i] = cands[i].ma
	}
	return searchResponse{OK: true, Query: q, Airings: out}
}

func isPlaceholderTitle(title string) bool {
	switch match.NormalizeTitle(title) {
	case "event ended", "event not started", "no event scheduled", "off air", "sign off":
		return true
	}
	return false
}

func (a *App) rpcTitle(ctx context.Context, rawID, rawKind string, viewer *holyarrs.Viewer) titleResponse {
	titleID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || titleID <= 0 {
		return titleResponse{OK: false, Error: "invalid title_id"}
	}
	tCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	res, err := a.matchLibraryTitle(tCtx, titleID, rawKind)
	if err != nil {
		return titleResponse{OK: false, Error: err.Error(), IsOwner: viewer != nil && viewer.Owner, ChannelsURL: a.cfg.ChannelsURL}
	}
	return titleResponse{
		OK:          true,
		IsOwner:     viewer != nil && viewer.Owner,
		ChannelsURL: a.cfg.ChannelsURL,
		MatchResult: res,
	}
}

func (a *App) rpcAction(ctx context.Context, nonce, action, encBody string, viewer *holyarrs.Viewer) actionResponse {
	if viewer == nil || !viewer.Owner {
		return actionResponse{OK: false, Action: action, Error: "owner permission required"}
	}
	if !a.nonces.valid(nonce, viewer.ID) {
		return actionResponse{OK: false, Action: action, Error: "expired or invalid page session; reload the page"}
	}

	timeout := 10 * time.Second
	if action == "import_recording" {
		timeout = 10 * time.Minute
	}
	actCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	switch action {
	case "record_airing":
		var in struct {
			Ref string `json:"ref"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.Ref == "" {
			return actionResponse{OK: false, Action: action, Error: "missing airing reference"}
		}
		ar, ok := a.cache.LookupAiring(in.Ref)
		if !ok {
			return actionResponse{OK: false, Action: action, Error: "airing no longer cached; refresh and try again"}
		}
		ch := ar.Channel
		chs := ar.Channels
		if len(chs) == 0 && ch != "" {
			chs = []string{ch}
		}
		name := ar.Title
		if ar.EpisodeTitle != "" {
			name = ar.Title + " - " + ar.EpisodeTitle
		}
		job, err := a.dvr.ScheduleJob(actCtx, channels.NewJobRequest{
			Name:         name,
			Time:         ar.Time,
			Duration:     ar.Duration,
			Channels:     chs,
			PaddingStart: int64(a.cfg.PaddingStartSec),
			PaddingEnd:   int64(a.cfg.PaddingEndSec),
			Airing:       ar,
		})
		if err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		snap := a.cache.Refresh(actCtx)
		a.updateHomeWidget(actCtx, snap)
		return actionResponse{OK: true, Action: action, ID: job.ID, Message: "Scheduled recording"}

	case "create_pass":
		var in struct {
			SeriesID string `json:"series_id"`
			Name     string `json:"name"`
			AllEps   bool   `json:"all_eps"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || strings.TrimSpace(in.SeriesID) == "" || strings.TrimSpace(in.Name) == "" {
			return actionResponse{OK: false, Action: action, Error: "series_id and name are required"}
		}
		ruleIn := channels.NewRuleRequest{
			Name:         strings.TrimSpace(in.Name),
			EQ:           map[string]string{"SeriesID": strings.TrimSpace(in.SeriesID)},
			PaddingStart: int64(a.cfg.PaddingStartSec),
			PaddingEnd:   int64(a.cfg.PaddingEndSec),
			Priority:     1,
		}
		if !in.AllEps {
			ruleIn.IN = map[string][]string{"Tags": {"New"}}
		}
		rule, err := a.dvr.CreateRule(actCtx, ruleIn)
		if err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		snap := a.cache.Refresh(actCtx)
		a.updateHomeWidget(actCtx, snap)
		return actionResponse{OK: true, Action: action, ID: rule.ID, Message: "Created Series Pass"}

	case "delete_job":
		var in struct {
			ID string `json:"id"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.ID == "" {
			return actionResponse{OK: false, Action: action, Error: "missing job id"}
		}
		if err := a.dvr.DeleteJob(actCtx, in.ID); err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		a.scanner.NoteJobCancelled(in.ID)
		a.reqwatch.NoteJobCancelled(in.ID)
		snap := a.cache.Refresh(actCtx)
		a.updateHomeWidget(actCtx, snap)
		return actionResponse{OK: true, Action: action, ID: in.ID, Message: "Cancelled recording"}

	case "delete_rule":
		var in struct {
			ID string `json:"id"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.ID == "" {
			return actionResponse{OK: false, Action: action, Error: "missing rule id"}
		}
		if err := a.dvr.DeleteRule(actCtx, in.ID); err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		snap := a.cache.Refresh(actCtx)
		a.updateHomeWidget(actCtx, snap)
		return actionResponse{OK: true, Action: action, ID: in.ID, Message: "Deleted pass"}

	case "import_recording":
		var in struct {
			FileID  string `json:"file_id"`
			TitleID int64  `json:"title_id"`
			Season  int    `json:"season"`
			Episode int    `json:"episode"`
			Replace bool   `json:"replace"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.FileID == "" {
			return actionResponse{OK: false, Action: action, Error: "file_id is required"}
		}
		rec, err := a.importer.ManualTrigger(actCtx, in.FileID, in.TitleID, in.Season, in.Episode, in.Replace)
		if err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		return actionResponse{OK: true, Action: action, ID: rec.FileID, Message: "Imported into " + rec.Target}

	case "dismiss_recording":
		var in struct {
			FileID string `json:"file_id"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.FileID == "" {
			return actionResponse{OK: false, Action: action, Error: "file_id is required"}
		}
		a.importer.Dismiss(in.FileID)
		return actionResponse{OK: true, Action: action, ID: in.FileID, Message: "Dismissed recording"}

	case "scan_opportunities":
		scanCtx := a.runCtx
		if scanCtx == nil {
			scanCtx = context.Background()
		}
		if a.scanner.StartAsync(scanCtx) {
			return actionResponse{OK: true, Action: action, Message: "Scan started"}
		}
		return actionResponse{OK: true, Action: action, Message: "Scan already running"}

	case "record_opportunity":
		var in struct {
			Ref       string `json:"ref"`
			Key       string `json:"key"`
			TitleID   int64  `json:"title_id"`
			SlotID    int64  `json:"slot_id"`
			Season    int    `json:"season"`
			Episode   int    `json:"episode"`
			IsUpgrade bool   `json:"is_upgrade"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.Ref == "" {
			return actionResponse{OK: false, Action: action, Error: "missing airing reference"}
		}
		job, err := a.scanner.RecordOpportunity(actCtx, in.Ref, in.Key, in.TitleID, in.SlotID, in.Season, in.Episode, in.IsUpgrade)
		if err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		snap := a.cache.Refresh(actCtx)
		a.updateHomeWidget(actCtx, snap)
		return actionResponse{OK: true, Action: action, ID: job.ID, Message: "Scheduled recording"}

	case "dismiss_opportunity":
		var in struct {
			Key string `json:"key"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.Key == "" {
			return actionResponse{OK: false, Action: action, Error: "missing opportunity key"}
		}
		a.scanner.DismissOpportunity(in.Key)
		return actionResponse{OK: true, Action: action, ID: in.Key, Message: "Dismissed opportunity"}

	case "dismiss_group":
		var in struct {
			TitleID int64  `json:"title_id"`
			Kind    string `json:"kind"`
			IsFAST  bool   `json:"is_fast"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.TitleID <= 0 {
			return actionResponse{OK: false, Action: action, Error: "invalid title_id"}
		}
		n := a.scanner.DismissGroup(in.TitleID, in.Kind, in.IsFAST)
		return actionResponse{OK: true, Action: action, Message: fmt.Sprintf("Dismissed %d items", n)}

	case "refresh_requests":
		scanCtx := a.runCtx
		if scanCtx == nil {
			scanCtx = context.Background()
		}
		if a.reqwatch.StartAsync(scanCtx) {
			return actionResponse{OK: true, Action: action, Message: "Refreshing requests"}
		}
		return actionResponse{OK: true, Action: action, Message: "Request refresh already running"}

	case "record_request":
		var in struct {
			AskID int64  `json:"ask_id"`
			Ref   string `json:"ref"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.AskID <= 0 || in.Ref == "" {
			return actionResponse{OK: false, Action: action, Error: "ask_id and ref are required"}
		}
		job, err := a.reqwatch.RecordRequestAiring(actCtx, in.AskID, in.Ref)
		if err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		snap := a.cache.Refresh(actCtx)
		a.updateHomeWidget(actCtx, snap)
		return actionResponse{OK: true, Action: action, ID: job.ID, Message: "Scheduled recording"}

	case "dismiss_request":
		var in struct {
			AskID int64 `json:"ask_id"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.AskID <= 0 {
			return actionResponse{OK: false, Action: action, Error: "invalid ask_id"}
		}
		a.reqwatch.DismissAsk(in.AskID)
		a.updateHomeWidget(actCtx, a.cache.Snapshot())
		return actionResponse{OK: true, Action: action, Message: "Dismissed request"}

	case "delete_recording":
		var in struct {
			FileID string `json:"file_id"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.FileID == "" {
			return actionResponse{OK: false, Action: action, Error: "file_id is required"}
		}
		if err := a.importer.DeleteFromDVR(actCtx, in.FileID); err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		snap := a.cache.Refresh(actCtx)
		a.updateHomeWidget(actCtx, snap)
		return actionResponse{OK: true, Action: action, ID: in.FileID, Message: "Moved recording to Channels DVR trash"}

	case "mark_watched_dvr":
		var in struct {
			FileID  string `json:"file_id"`
			Watched bool   `json:"watched"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.FileID == "" {
			return actionResponse{OK: false, Action: action, Error: "file_id is required"}
		}
		if err := a.importer.SetWatchedDVR(actCtx, in.FileID, in.Watched); err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		a.cache.Refresh(actCtx)
		msg := "Marked unwatched on Channels DVR"
		if in.Watched {
			msg = "Marked watched on Channels DVR"
		}
		return actionResponse{OK: true, Action: action, ID: in.FileID, Message: msg}

	case "redetect_comskip":
		var in struct {
			FileID string `json:"file_id"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.FileID == "" {
			return actionResponse{OK: false, Action: action, Error: "file_id is required"}
		}
		if err := a.importer.RedetectCommercials(actCtx, in.FileID); err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		a.cache.Refresh(actCtx)
		return actionResponse{OK: true, Action: action, ID: in.FileID, Message: "Queued commercial detection"}

	case "send_import_webhook":
		var in struct {
			FileID string `json:"file_id"`
		}
		if err := decodeB64JSON(encBody, &in); err != nil || in.FileID == "" {
			return actionResponse{OK: false, Action: action, Error: "file_id is required"}
		}
		if err := a.importer.SendWebhook(actCtx, in.FileID); err != nil {
			return actionResponse{OK: false, Action: action, Error: err.Error()}
		}
		return actionResponse{OK: true, Action: action, ID: in.FileID, Message: "Sent post-import webhook"}

	default:
		return actionResponse{OK: false, Action: action, Error: fmt.Sprintf("unknown action %q", action)}
	}
}

type recordingsResponse struct {
	OK                   bool                     `json:"ok"`
	IsOwner              bool                     `json:"is_owner"`
	FolderGranted        bool                     `json:"folder_granted"`
	AutoImport           bool                     `json:"auto_import"`
	AutoCleanupMode      string                   `json:"auto_cleanup_mode"`
	AutoCleanupAfterDays int                      `json:"auto_cleanup_after_days"`
	SyncWatchedToDVR     bool                     `json:"sync_watched_to_dvr"`
	WatchHistoryEnabled  bool                     `json:"watch_history_enabled"`
	WebhookConfigured    bool                     `json:"webhook_configured"`
	Recordings           []importer.RecordingView `json:"recordings"`
}

func (a *App) rpcRecordings(ctx context.Context, viewer *holyarrs.Viewer) recordingsResponse {
	a.importer.SyncForPage(ctx)
	mode, days, syncWatched, watchOn := a.importer.CleanupMeta()
	return recordingsResponse{
		OK:                   true,
		IsOwner:              viewer != nil && viewer.Owner,
		FolderGranted:        a.cfg.DVRFolder != "",
		AutoImport:           a.cfg.AutoImportEnabled,
		AutoCleanupMode:      mode,
		AutoCleanupAfterDays: days,
		SyncWatchedToDVR:     syncWatched,
		WatchHistoryEnabled:  watchOn,
		WebhookConfigured:    a.importer.WebhookConfigured(),
		Recordings:           a.importer.List(),
	}
}

type opportunitiesResponse struct {
	OK      bool `json:"ok"`
	IsOwner bool `json:"is_owner"`
	scanner.ScanResult
}

func (a *App) rpcOpportunities(viewer *holyarrs.Viewer) opportunitiesResponse {
	return opportunitiesResponse{
		OK:         true,
		IsOwner:    viewer != nil && viewer.Owner,
		ScanResult: a.scanner.Snapshot(),
	}
}

type requestsResponse struct {
	OK      bool `json:"ok"`
	IsOwner bool `json:"is_owner"`
	reqwatch.Snapshot
}

func (a *App) rpcRequests(viewer *holyarrs.Viewer) requestsResponse {
	return requestsResponse{
		OK:       true,
		IsOwner:  viewer != nil && viewer.Owner,
		Snapshot: a.reqwatch.Snapshot(),
	}
}

type libSearchResponse struct {
	OK     bool                    `json:"ok"`
	Error  string                  `json:"error,omitempty"`
	Titles []holyarrs.TitleSummary `json:"titles"`
}

func (a *App) rpcLibSearch(ctx context.Context, encQuery string) libSearchResponse {
	var in struct {
		Q string `json:"q"`
	}
	if err := decodeB64JSON(encQuery, &in); err != nil {
		return libSearchResponse{OK: false, Error: "invalid search query", Titles: []holyarrs.TitleSummary{}}
	}
	lCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	titles, err := a.ha.SearchLibrary(lCtx, in.Q)
	if err != nil {
		return libSearchResponse{OK: false, Error: err.Error(), Titles: []holyarrs.TitleSummary{}}
	}
	if len(titles) > 10 {
		titles = titles[:10]
	}
	return libSearchResponse{OK: true, Titles: titles}
}

func decodeB64JSON(encoded string, dst any) error {
	if len(encoded) == 0 || len(encoded) > 1024 || !b64SafeRe.MatchString(encoded) {
		return errors.New("invalid payload encoding")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func jsonpAnswer(cb string, payload any) holyarrs.FeedAnswer {
	b, err := json.Marshal(payload)
	if err != nil {
		b = []byte(`{"ok":false,"error":"encoding error"}`)
	}
	body := fmt.Sprintf("window.__cdvrDone(%q,%s);", cb, string(b))
	return holyarrs.FeedAnswer{
		Status: 200,
		Type:   "text/javascript; charset=utf-8",
		Body:   []byte(body),
	}
}
