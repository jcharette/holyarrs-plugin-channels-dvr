package reqwatch

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
	"holyarrs-plugin-channels-dvr/internal/match"
)

type fakeEnv struct {
	mu          sync.Mutex
	asks        map[string][]holyarrs.Ask
	episodes    map[string][]holyarrs.EpisodeView
	airings     []channels.Airing
	jobs        []channels.Job
	createdJobs []channels.NewJobRequest
	haSrv       *httptest.Server
	dvrSrv      *httptest.Server
}

func newFakeEnv(t *testing.T) *fakeEnv {
	t.Helper()
	fe := &fakeEnv{
		asks:     map[string][]holyarrs.Ask{"asked": {}, "approved": {}},
		episodes: map[string][]holyarrs.EpisodeView{},
	}
	fe.haSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fe.mu.Lock()
		defer fe.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/asks" {
			st := r.URL.Query().Get("state")
			_ = json.NewEncoder(w).Encode(map[string]any{"asks": fe.asks[st]})
			return
		}
		if len(r.URL.Path) > len("/api/v1/titles/") {
			_ = json.NewEncoder(w).Encode(map[string]any{"episodes": fe.episodes[r.URL.Path]})
			return
		}
		http.NotFound(w, r)
	}))
	fe.dvrSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fe.mu.Lock()
		defer fe.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Version: "test"})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Status: "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(channels.Lineups{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/jobs":
			_ = json.NewEncoder(w).Encode(fe.jobs)
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]channels.Rule{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/files":
			_ = json.NewEncoder(w).Encode([]channels.DVRFile{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/guide/search/airings":
			_ = json.NewEncoder(w).Encode(fe.airings)
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/jobs/new":
			var req channels.NewJobRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			fe.createdJobs = append(fe.createdJobs, req)
			id := "job-" + string(rune('a'+len(fe.createdJobs)-1))
			job := channels.Job{ID: id, Name: req.Name, Time: req.Time, Duration: req.Duration, Channels: req.Channels, Airing: req.Airing}
			fe.jobs = append(fe.jobs, job)
			_ = json.NewEncoder(w).Encode(job)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		fe.haSrv.Close()
		fe.dvrSrv.Close()
	})
	return fe
}

func (fe *fakeEnv) newManager(t *testing.T, mode string, delayMin, maxPerScan, maxPending int) *Manager {
	t.Helper()
	cfg := config.Config{
		HolyArrsTarget:          fe.haSrv.URL,
		HolyArrsToken:           "tok",
		DataDir:                 t.TempDir(),
		ChannelsURL:             fe.dvrSrv.URL,
		ExcludeSources:          []string{"M3U-Tunarr", "VIRTUAL"},
		PaddingStartSec:         60,
		PaddingEndSec:           180,
		AutoRecordRequests:      mode,
		RequestFallbackDelayMin: delayMin,
		AutoRecordMaxPerScan:    maxPerScan,
		AutoRecordMaxPending:    maxPending,
	}
	dvr := channels.NewClient(cfg.ChannelsURL)
	cache := channels.NewCache(dvr)
	ha := holyarrs.NewClient(cfg.HolyArrsTarget, cfg.HolyArrsToken)
	filter := match.NewSourceFilter(cfg.ExcludeSources)
	return NewManager(cfg, dvr, cache, ha, filter, nil)
}

func intPtr(v int) *int              { return &v }
func int64Ptr(v int64) *int64        { return &v }
func timePtr(v time.Time) *time.Time { return &v }

func TestSyncMatchingAndOffMode(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	fe := newFakeEnv(t)
	fe.asks["asked"] = []holyarrs.Ask{
		{ID: 1, Kind: "movie", Name: "Heat", Year: intPtr(1995), State: "asked", AskedAt: now.Add(-time.Hour)},
		{ID: 2, Kind: "artist", Name: "Radiohead", State: "asked", AskedAt: now.Add(-time.Hour)},
	}
	fe.asks["approved"] = []holyarrs.Ask{
		{ID: 3, Kind: "show", Name: "Severance", State: "approved", TitleID: int64Ptr(10), Seasons: []int{2}, AskedAt: now.Add(-2 * time.Hour), DecidedAt: timePtr(now.Add(-time.Hour))},
	}
	fid := int64(99)
	fe.episodes["/api/v1/titles/10/episodes"] = []holyarrs.EpisodeView{
		{Season: 2, Episode: 1, Slots: []holyarrs.EpisodeSlot{{State: "present", FileID: &fid}}},
	}
	fe.airings = []channels.Airing{
		{Title: "Heat", ReleaseYear: 1995, Categories: []string{"Movie"}, Channel: "5.1", Source: "OTA", Time: now.Add(2 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
		{Title: "Heat", ReleaseYear: 1995, Categories: []string{"Movie"}, Channel: "900", Source: "M3U-Tunarr", Time: now.Add(3 * time.Hour).Unix(), Duration: 7200},
		{Title: "Heat", ReleaseYear: 1995, Categories: []string{"Movie"}, Channel: "800", Source: "M3U-FastChannels Pluto TV US", Time: now.Add(4 * time.Hour).Unix(), Duration: 7200},
		{Title: "Severance", SeriesID: "s1", SeasonNumber: 1, EpisodeNumber: 1, Channel: "10", Source: "TVE-Philo", Time: now.Add(5 * time.Hour).Unix(), Duration: 3600},
		{Title: "Severance", SeriesID: "s1", SeasonNumber: 2, EpisodeNumber: 1, Channel: "10", Source: "TVE-Philo", Time: now.Add(6 * time.Hour).Unix(), Duration: 3600},
		{Title: "Severance", SeriesID: "s1", SeasonNumber: 2, EpisodeNumber: 2, EpisodeTitle: "Hello", Channel: "10", Source: "TVE-Philo", Time: now.Add(7 * time.Hour).Unix(), Duration: 3600, Tags: []string{"HD"}},
	}

	m := fe.newManager(t, config.AutoRecordReqOff, 30, 5, 10)
	m.SetNow(func() time.Time { return now })
	snap := m.Sync(context.Background())

	if len(fe.createdJobs) != 0 {
		t.Fatalf("off mode scheduled %d jobs, want 0", len(fe.createdJobs))
	}
	if snap.PendingCount != 1 || snap.ApprovedCount != 1 || snap.AiringSoonCount != 2 {
		t.Fatalf("unexpected counts: %+v", snap)
	}
	if snap.Requests[0].AskID != 1 || snap.Requests[0].DirectCount != 1 || snap.Requests[0].FASTCount != 1 {
		t.Fatalf("unexpected movie match: %+v", snap.Requests[0])
	}
	if snap.Requests[1].AskID != 3 || len(snap.Requests[1].Airings) != 1 || snap.Requests[1].Airings[0].EpisodeNumber != 2 {
		t.Fatalf("expected only Severance S02E02, got %+v", snap.Requests[1].Airings)
	}
}

func TestAutoRecordOnApproveAndGuards(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	fe := newFakeEnv(t)
	fe.asks["asked"] = []holyarrs.Ask{
		{ID: 1, Kind: "movie", Name: "Pending Film", Year: intPtr(2020), State: "asked", AskedAt: now.Add(-time.Hour)},
	}
	fe.asks["approved"] = []holyarrs.Ask{
		{ID: 2, Kind: "movie", Name: "Target Film", Year: intPtr(2022), State: "approved", TitleID: int64Ptr(20), AskedAt: now.Add(-2 * time.Hour), DecidedAt: timePtr(now.Add(-time.Minute))},
		{ID: 3, Kind: "movie", Name: "FourK Film", Year: intPtr(2023), State: "approved", TitleID: int64Ptr(21), FourK: true, AskedAt: now.Add(-2 * time.Hour), DecidedAt: timePtr(now.Add(-time.Minute))},
		{ID: 4, Kind: "movie", Name: "Downloading Film", Year: intPtr(2024), State: "approved", TitleID: int64Ptr(22), Step: &holyarrs.AskStep{Kind: "downloading"}, AskedAt: now.Add(-2 * time.Hour), DecidedAt: timePtr(now.Add(-time.Minute))},
		{ID: 5, Kind: "movie", Name: "FAST Only Film", Year: intPtr(2019), State: "approved", TitleID: int64Ptr(23), AskedAt: now.Add(-2 * time.Hour), DecidedAt: timePtr(now.Add(-time.Minute))},
	}
	fe.airings = []channels.Airing{
		{Title: "Pending Film", ReleaseYear: 2020, Categories: []string{"Movie"}, Channel: "5.1", Source: "OTA", Time: now.Add(time.Hour).Unix(), Duration: 7200},
		{Title: "Target Film", ReleaseYear: 2022, Categories: []string{"Movie"}, Channel: "5.1", Source: "OTA", Time: now.Add(2 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
		{Title: "Target Film", ReleaseYear: 2022, Categories: []string{"Movie"}, Channel: "6.1", Source: "OTA", Time: now.Add(4 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
		{Title: "FourK Film", ReleaseYear: 2023, Categories: []string{"Movie"}, Channel: "5.1", Source: "OTA", Time: now.Add(2 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
		{Title: "Downloading Film", ReleaseYear: 2024, Categories: []string{"Movie"}, Channel: "5.1", Source: "OTA", Time: now.Add(2 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
		{Title: "FAST Only Film", ReleaseYear: 2019, Categories: []string{"Movie"}, Channel: "801", Source: "M3U-FastChannels Samsung TV Plus US", Time: now.Add(2 * time.Hour).Unix(), Duration: 7200},
	}

	m := fe.newManager(t, config.AutoRecordReqOnApprove, 30, 5, 10)
	m.SetNow(func() time.Time { return now })
	snap := m.Sync(context.Background())

	if len(fe.createdJobs) != 1 || fe.createdJobs[0].Airing.Title != "Target Film" {
		t.Fatalf("expected only Target Film auto-scheduled, got %+v", fe.createdJobs)
	}
	if snap.AutoScheduled != 1 {
		t.Fatalf("AutoScheduled = %d, want 1", snap.AutoScheduled)
	}

	statusByID := map[int64]string{}
	for _, r := range snap.Requests {
		statusByID[r.AskID] = r.AutoStatus
	}
	if statusByID[3] != status4KManual {
		t.Errorf("FourK Film AutoStatus = %q, want %q", statusByID[3], status4KManual)
	}
	if statusByID[4] != statusHasDownload {
		t.Errorf("Downloading Film AutoStatus = %q, want %q", statusByID[4], statusHasDownload)
	}

	// Cancelling the auto-scheduled job suppresses re-scheduling on next Sync.
	jobID := fe.jobs[0].ID
	fe.jobs = nil
	m.NoteJobCancelled(jobID)
	m.Sync(context.Background())
	if len(fe.createdJobs) != 1 {
		t.Fatalf("cancelled job should not be re-scheduled; createdJobs=%d", len(fe.createdJobs))
	}
}

func TestAutoRecordFallbackDelayAndDismiss(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	fe := newFakeEnv(t)
	fe.asks["approved"] = []holyarrs.Ask{
		{ID: 7, Kind: "movie", Name: "Delayed Film", Year: intPtr(2021), State: "approved", TitleID: int64Ptr(30), AskedAt: now.Add(-time.Hour), DecidedAt: timePtr(now.Add(-10 * time.Minute))},
	}
	fe.airings = []channels.Airing{
		{Title: "Delayed Film", ReleaseYear: 2021, Categories: []string{"Movie"}, Channel: "5.1", Source: "OTA", Time: now.Add(3 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
	}

	m := fe.newManager(t, config.AutoRecordReqFallback, 30, 5, 10)
	m.SetNow(func() time.Time { return now })
	snap := m.Sync(context.Background())
	if len(fe.createdJobs) != 0 {
		t.Fatalf("expected 0 jobs during fallback delay, got %d", len(fe.createdJobs))
	}
	if len(snap.Requests) != 1 || snap.Requests[0].AutoStatus != statusWaiting {
		t.Fatalf("expected waiting_delay, got %+v", snap.Requests)
	}

	// Advance past 30m delay -> auto-schedules.
	later := now.Add(25 * time.Minute)
	m.SetNow(func() time.Time { return later })
	snap = m.Sync(context.Background())
	if len(fe.createdJobs) != 1 || snap.AutoScheduled != 1 {
		t.Fatalf("expected 1 job after delay elapsed, got created=%d auto=%d", len(fe.createdJobs), snap.AutoScheduled)
	}

	// DismissAsk prevents future auto-scheduling even with a new ask state.
	m.DismissAsk(7)
	if m.AiringSoonCount() != 0 {
		t.Fatalf("expected AiringSoonCount=0 after dismiss, got %d", m.AiringSoonCount())
	}
}

func TestAutoRecordSkipsMidAiringAndDeviceMappedFAST(t *testing.T) {
	now := time.Date(2027, 1, 2, 15, 15, 0, 0, time.UTC)
	fe := newFakeEnv(t)
	fe.asks["approved"] = []holyarrs.Ask{
		{ID: 11, Kind: "movie", Name: "Heat", Year: intPtr(1995), State: "approved", TitleID: int64Ptr(10), AskedAt: now.Add(-time.Hour), DecidedAt: timePtr(now.Add(-time.Hour))},
	}
	fe.airings = []channels.Airing{
		// In-progress OTA airing must not be auto-scheduled.
		{Title: "Heat", ReleaseYear: 1995, Categories: []string{"Movie"}, Channel: "5.1", Source: "tms", Time: now.Add(-10 * time.Minute).Unix(), Duration: 7200, Tags: []string{"HD"}},
		// Future TMS airing mapped to Pluto TV must be flagged FAST and skipped by auto-record.
		{Title: "Heat", ReleaseYear: 1995, Categories: []string{"Movie"}, Channel: "200202", Source: "tms", Time: now.Add(time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
		// Future OTA airing should be auto-scheduled.
		{Title: "Heat", ReleaseYear: 1995, Categories: []string{"Movie"}, Channel: "5.1", Source: "tms", Time: now.Add(3 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD"}},
	}

	m := fe.newManager(t, config.AutoRecordReqOnApprove, 30, 5, 10)
	m.filter.SetDevices([]channels.Device{
		{DeviceID: "10C06D6C", FriendlyName: "HDFX-4K", Channels: []channels.DeviceChannel{{GuideNumber: "5.1"}}},
		{DeviceID: "M3U-FastChannels Pluto TV US", FriendlyName: "FastChannels Pluto TV US", Channels: []channels.DeviceChannel{{GuideNumber: "200202"}}},
	})
	m.SetNow(func() time.Time { return now })

	snap := m.Sync(context.Background())
	if len(fe.createdJobs) != 1 || snap.AutoScheduled != 1 {
		t.Fatalf("expected 1 auto-scheduled job, got created=%d auto=%d", len(fe.createdJobs), snap.AutoScheduled)
	}
	if fe.createdJobs[0].Time != now.Add(3*time.Hour).Unix() {
		t.Fatalf("scheduled wrong airing time: got %d, want %d", fe.createdJobs[0].Time, now.Add(3*time.Hour).Unix())
	}
	if len(snap.Requests) != 1 {
		t.Fatalf("expected 1 request match, got %d", len(snap.Requests))
	}
	for _, a := range snap.Requests[0].Airings {
		if a.Channel == "200202" && (!a.IsFAST || a.SourceBadge != "Pluto") {
			t.Fatalf("expected channel 200202 to be tagged Pluto/FAST, got %+v", a)
		}
	}
}

func TestAutoRecordSkipsCoolingDownChannelAndFailsOver(t *testing.T) {
	now := time.Date(2027, 1, 2, 16, 0, 0, 0, time.UTC)
	fe := newFakeEnv(t)
	fe.asks["approved"] = []holyarrs.Ask{
		{ID: 19, Kind: "movie", Name: "Collateral", Year: intPtr(2004), State: "approved", TitleID: int64Ptr(99), AskedAt: now.Add(-time.Hour), DecidedAt: timePtr(now.Add(-time.Hour))},
	}
	fe.jobs = []channels.Job{
		{
			ID:        "j-fail-6112",
			Time:      now.Add(-30 * time.Minute).Unix(),
			UpdatedAt: now.Add(-10 * time.Minute).UnixMilli(),
			Duration:  3600,
			Channels:  []string{"6112"},
			Failed:    true,
			Error:     "403 Forbidden",
			Airing:    channels.Airing{Channel: "6112"},
		},
	}
	fe.airings = []channels.Airing{
		// Higher-res but cooling down -> must fail over to 5741.
		{Title: "Collateral", ReleaseYear: 2004, Categories: []string{"Movie"}, Channel: "6112", Source: "tms", Time: now.Add(time.Hour).Unix(), Duration: 7200, Tags: []string{"HD 1080i"}},
		// Healthy alternate channel.
		{Title: "Collateral", ReleaseYear: 2004, Categories: []string{"Movie"}, Channel: "5741", Source: "tms", Time: now.Add(2 * time.Hour).Unix(), Duration: 7200, Tags: []string{"HD 720p"}},
	}

	m := fe.newManager(t, config.AutoRecordReqOnApprove, 30, 5, 10)
	m.SetNow(func() time.Time { return now })
	m.cache.Refresh(context.Background())

	snap := m.Sync(context.Background())
	if len(fe.createdJobs) != 1 || snap.AutoScheduled != 1 {
		t.Fatalf("expected 1 auto-scheduled job, got created=%d auto=%d", len(fe.createdJobs), snap.AutoScheduled)
	}
	if fe.createdJobs[0].Channels[0] != "5741" {
		t.Fatalf("expected failover to ch 5741, got %+v", fe.createdJobs[0])
	}
}
