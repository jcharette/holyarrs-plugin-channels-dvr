package dvrsource

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/importer"
	"holyarrs-plugin-channels-dvr/internal/match"
)

const version = "0.2.0"

// AddJob mirrors HolyArrs hooks.AddJob.
type AddJob struct {
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	File     []byte `json:"file,omitempty"`
}

// DownloadFile mirrors HolyArrs downloads.File.
type DownloadFile struct {
	Name     string  `json:"name"`
	Size     int64   `json:"size"`
	Progress float64 `json:"progress"`
	Priority int     `json:"priority"`
}

// DownloadJob mirrors HolyArrs downloads.Job JSON field names.
type DownloadJob struct {
	ID          string         `json:"ID"`
	Name        string         `json:"Name"`
	Category    string         `json:"Category"`
	Tags        []string       `json:"Tags,omitempty"`
	SavePath    string         `json:"SavePath"`
	ContentPath string         `json:"ContentPath"`
	Size        int64          `json:"Size"`
	Progress    float64        `json:"Progress"`
	Speed       int64          `json:"Speed"`
	ETA         int64          `json:"ETA"`
	State       string         `json:"State"`
	Detail      string         `json:"Detail"`
	Files       []DownloadFile `json:"Files,omitempty"`
}

// Handler implements HolyArrs' sources.releases and sources.downloader hooks.
type Handler struct {
	cfg    config.Config
	dvr    *channels.Client
	cache  *channels.Cache
	filter *match.SourceFilter
	store  *store
	now    func() time.Time
}

// NewHandler constructs a Handler for Channels DVR Indexer & Downloader hooks.
func NewHandler(cfg config.Config, dvr *channels.Client, cache *channels.Cache, filter *match.SourceFilter) *Handler {
	return &Handler{
		cfg:    cfg,
		dvr:    dvr,
		cache:  cache,
		filter: filter,
		store:  newStore(cfg.DataDir),
		now:    time.Now,
	}
}

// SetNow overrides the clock for tests.
func (h *Handler) SetNow(fn func() time.Time) {
	if fn != nil {
		h.now = fn
	}
}

// HandleDownloaderOp processes one op from GET /api/v1/plugin-hooks/downloader.
func (h *Handler) HandleDownloaderOp(ctx context.Context, op string, raw json.RawMessage) (any, string) {
	switch op {
	case "health":
		snap := h.cache.Snapshot()
		if !snap.Connected {
			snap = h.cache.Refresh(ctx)
		}
		if !snap.Connected {
			return nil, "Channels DVR is unreachable"
		}
		return map[string]string{"version": version}, ""

	case "add":
		var in AddJob
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, "invalid add payload"
		}
		id, err := h.add(ctx, in)
		if err != nil {
			return nil, err.Error()
		}
		return map[string]string{"id": id}, ""

	case "list":
		var in struct {
			Category string `json:"category"`
		}
		_ = json.Unmarshal(raw, &in)
		return h.list(in.Category), ""

	case "get":
		var in struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &in); err != nil || in.ID == "" {
			return nil, "missing id"
		}
		j, ok := h.get(in.ID)
		if !ok {
			return nil, "download not found in the Downloader"
		}
		return j, ""

	case "remove":
		var in struct {
			ID          string `json:"id"`
			DeleteFiles bool   `json:"delete_files"`
		}
		if err := json.Unmarshal(raw, &in); err != nil || in.ID == "" {
			return nil, "missing id"
		}
		if err := h.remove(ctx, in.ID, in.DeleteFiles); err != nil {
			return nil, err.Error()
		}
		return map[string]bool{"ok": true}, ""

	case "pause", "resume":
		return nil, "not supported"

	default:
		return nil, "unsupported downloader op"
	}
}

func (h *Handler) add(ctx context.Context, in AddJob) (string, error) {
	var desc GrabDescriptor
	if len(in.File) == 0 || json.Unmarshal(in.File, &desc) != nil || desc.Airing.Time == 0 {
		return "", errors.New("missing or invalid Channels DVR grab descriptor")
	}
	ar := desc.Airing
	// Reuse existing active job if one is already scheduled for the same channel+time.
	snap := h.cache.Snapshot()
	for _, j := range snap.Jobs {
		if j.Skipped || j.Failed || j.Dead {
			continue
		}
		if j.Airing.Channel == ar.Channel && j.Airing.Time == ar.Time {
			id := "cdvr-" + j.ID
			h.store.put(Tracked{
				ID:       id,
				JobID:    j.ID,
				Name:     in.Name,
				Category: in.Category,
				Airing:   ar,
				AddedAt:  h.now().Unix(),
			})
			return id, nil
		}
	}

	chs := ar.Channels
	if len(chs) == 0 && ar.Channel != "" {
		chs = []string{ar.Channel}
	}
	jobName := ar.Title
	if ar.EpisodeTitle != "" {
		jobName = ar.Title + " - " + ar.EpisodeTitle
	}
	job, err := h.dvr.ScheduleJob(ctx, channels.NewJobRequest{
		Name:         jobName,
		Time:         ar.Time,
		Duration:     ar.Duration,
		Channels:     chs,
		PaddingStart: int64(h.cfg.PaddingStartSec),
		PaddingEnd:   int64(h.cfg.PaddingEndSec),
		Airing:       ar,
	})
	if err != nil {
		return "", err
	}
	id := "cdvr-" + job.ID
	h.store.put(Tracked{
		ID:       id,
		JobID:    job.ID,
		Name:     in.Name,
		Category: in.Category,
		Airing:   ar,
		AddedAt:  h.now().Unix(),
	})
	h.cache.Refresh(ctx)
	return id, nil
}

func (h *Handler) list(category string) []DownloadJob {
	tracked := h.store.list(category)
	snap := h.cache.Snapshot()
	out := make([]DownloadJob, 0, len(tracked))
	for _, t := range tracked {
		out = append(out, h.reconcile(t, snap))
	}
	return out
}

func (h *Handler) get(id string) (DownloadJob, bool) {
	t, ok := h.store.get(id)
	if !ok {
		return DownloadJob{}, false
	}
	return h.reconcile(t, h.cache.Snapshot()), true
}

func (h *Handler) remove(ctx context.Context, id string, deleteFiles bool) error {
	t, ok := h.store.delete(id)
	if !ok {
		return nil
	}
	if !deleteFiles {
		return nil
	}
	// Cancel only if it has not aired yet; never delete recorded DVR files.
	if h.now().Unix() < t.Airing.Time && t.JobID != "" {
		if err := h.dvr.DeleteJob(ctx, t.JobID); err != nil {
			return err
		}
		h.cache.Refresh(ctx)
		return nil
	}
	return errors.New("deleting Channels DVR recording files is not supported")
}

func (h *Handler) reconcile(t Tracked, snap channels.Snapshot) DownloadJob {
	now := h.now()
	nowSec := now.Unix()
	name := t.Name
	if name == "" {
		name = match.ReleaseName(t.Airing)
	}
	base := DownloadJob{
		ID:       t.ID,
		Name:     name,
		Category: t.Category,
		Tags:     []string{"holyarrs-keep"},
		SavePath: h.cfg.DVRFolder,
	}

	var matchedFile *channels.DVRFile
	for i := range snap.Files {
		f := &snap.Files[i]
		if (t.FileID != "" && f.ID == t.FileID) || (t.JobID != "" && f.JobID == t.JobID) ||
			(f.Airing.Channel != "" && f.Airing.Channel == t.Airing.Channel && f.Airing.Time == t.Airing.Time) {
			matchedFile = f
			break
		}
	}

	if matchedFile != nil {
		if matchedFile.IsPartial() || matchedFile.Deleted {
			base.State = "failed"
			base.Detail = "recording cancelled, corrupted, or deleted"
			return base
		}
		if !matchedFile.Completed {
			base.State = "downloading"
			base.Progress = recordingProgress(nowSec, t.Airing.Time, t.Airing.Duration)
			base.ETA = max(0, (t.Airing.Time+t.Airing.Duration)-nowSec)
			base.Detail = "recording"
			return base
		}
		var comskipDone bool
		if channels.FileProcessingActive(snap.DVR.Activity, matchedFile.ID) {
			comskipDone = false
		} else {
			comskipDone = !h.cfg.WaitForComskip ||
				strings.TrimSpace(matchedFile.CommercialDetectSource) != "" ||
				len(matchedFile.Commercials) > 0
			updatedSec := matchedFile.UpdatedAt
			if updatedSec > 1_000_000_000_000 {
				updatedSec /= 1000
			}
			if !comskipDone && updatedSec > 0 &&
				nowSec-updatedSec >= int64(h.cfg.ComskipTimeoutMin)*60 {
				comskipDone = true
			}
		}
		if !comskipDone {
			base.State = "downloading"
			base.Progress = 0.90
			base.Detail = "comskip processing"
			return base
		}
		if h.cfg.DVRFolder == "" {
			base.State = "downloading"
			base.Progress = 0.95
			base.Detail = "grant dvr folder in plugin settings"
			return base
		}
		fullPath, sz, err := importer.SafeFilePath(h.cfg.DVRFolder, matchedFile.Path)
		if err != nil {
			base.State = "failed"
			base.Detail = err.Error()
			return base
		}
		base.State = "finished"
		base.Progress = 1.0
		base.Size = sz
		base.ContentPath = fullPath
		base.Detail = "ready to import"
		base.Files = []DownloadFile{{Name: matchedFile.Path, Size: sz, Progress: 1.0, Priority: 1}}
		return base
	}

	for _, j := range snap.Jobs {
		if j.ID != t.JobID {
			continue
		}
		if j.Failed || j.Dead {
			base.State = "failed"
			if j.Error != "" {
				base.Detail = j.Error
			} else {
				base.Detail = "recording job failed"
			}
			return base
		}
		if j.Skipped {
			base.State = "failed"
			base.Detail = "recording skipped by Channels DVR"
			return base
		}
		break
	}

	if nowSec < t.Airing.Time {
		base.State = "queued"
		base.Progress = 0
		base.ETA = max(0, (t.Airing.Time+t.Airing.Duration)-nowSec)
		base.Detail = "scheduled"
		return base
	}
	if nowSec < t.Airing.Time+t.Airing.Duration {
		base.State = "downloading"
		base.Progress = recordingProgress(nowSec, t.Airing.Time, t.Airing.Duration)
		base.ETA = max(0, (t.Airing.Time+t.Airing.Duration)-nowSec)
		base.Detail = "recording"
		return base
	}
	// Post-airing grace while Channels DVR flushes the finished file entry.
	base.State = "downloading"
	base.Progress = 0.88
	base.Detail = "finalizing recording"
	return base
}

func recordingProgress(nowSec, start, dur int64) float64 {
	if dur <= 0 {
		return 0.5
	}
	elapsed := float64(nowSec - start)
	frac := elapsed / float64(dur)
	if frac < 0.05 {
		return 0.05
	}
	if frac > 0.85 {
		return 0.85
	}
	return frac
}

// IsUnsupportedErr reports whether msg marks an unsupported remove operation.
func IsUnsupportedErr(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "not supported")
}
