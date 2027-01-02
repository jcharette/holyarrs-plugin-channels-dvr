package scanner

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestScanFindsMissingAndUpgradesAndRanksSources(t *testing.T) {
	now := time.Unix(1700000000, 0)
	var mu sync.Mutex
	var scheduled []channels.NewJobRequest

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(channels.Lineups{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/jobs":
			_ = json.NewEncoder(w).Encode([]channels.Job{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]channels.Rule{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/files":
			_ = json.NewEncoder(w).Encode([]channels.DVRFile{})
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_ = json.NewEncoder(w).Encode([]channels.Device{
				{DeviceID: "10C06D6C", FriendlyName: "OTA"},
				{DeviceID: "M3U-Tunarr", FriendlyName: "Tunarr"},
				{DeviceID: "M3U-FastChannels Pluto TV US", FriendlyName: "Pluto"},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/devices/10C06D6C/guide":
			_ = json.NewEncoder(w).Encode([]channels.GuideChannelEntry{
				{
					Airings: []channels.Airing{
						{
							Source:      "tms",
							Channel:     "5.1",
							Time:        now.Unix() + 3600,
							Duration:    7200,
							Title:       "Low Quality Movie (2020)",
							ReleaseYear: 2020,
							Categories:  []string{"Movie"},
							Tags:        []string{"HD", "1080i"},
							ProgramID:   "MV100",
						},
						{
							Source:      "tms",
							Channel:     "5.1",
							Time:        now.Unix() + 5400,
							Duration:    7200,
							Title:       "BluRay Movie (2021)",
							ReleaseYear: 2021,
							Categories:  []string{"Movie"},
							Tags:        []string{"HD", "1080i"},
							ProgramID:   "MV200",
						},
						{
							Source:      "tms",
							Channel:     "5.1",
							Time:        now.Unix() + 7200,
							Duration:    7200,
							Title:       "Protected Movie (2022)",
							ReleaseYear: 2022,
							Categories:  []string{"Movie"},
							Tags:        []string{"HD", "1080i"},
							ProgramID:   "MV300",
						},
						{
							Source:        "tms",
							Channel:       "4.1",
							Time:          now.Unix() + 9000,
							Duration:      1800,
							Title:         "Great Show",
							EpisodeTitle:  "Missing Ep",
							SeasonNumber:  2,
							EpisodeNumber: 3,
							Categories:    []string{"Episode"},
							Tags:          []string{"HD", "720p"},
							ProgramID:     "EP001",
						},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/devices/M3U-FastChannels Pluto TV US/guide":
			_ = json.NewEncoder(w).Encode([]channels.GuideChannelEntry{
				{
					Airings: []channels.Airing{
						{
							Source:      "xmltv:FastChannels",
							Channel:     "2001",
							Time:        now.Unix() + 1800,
							Duration:    7200,
							Title:       "Missing Movie (2019)",
							ReleaseYear: 2019,
							Categories:  []string{"Movie"},
							Genres:      []string{"Pluto TV"},
						},
						{
							// FAST upgrade must be ignored for owned Low Quality Movie.
							Source:      "xmltv:FastChannels",
							Channel:     "2002",
							Time:        now.Unix() + 1800,
							Duration:    7200,
							Title:       "Low Quality Movie (2020)",
							ReleaseYear: 2020,
							Categories:  []string{"Movie"},
							Genres:      []string{"Pluto TV"},
							Tags:        []string{"4K"},
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/jobs/new":
			var req channels.NewJobRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			mu.Lock()
			scheduled = append(scheduled, req)
			id := fmt.Sprintf("auto-%d", len(scheduled))
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(channels.Job{ID: id, Name: req.Name})
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/titles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"titles": []holyarrs.BriefTitle{
					{ID: 1, Kind: "movie", Name: "Missing Movie", Slots: []holyarrs.BriefSlot{{State: "wanted"}}},
					{ID: 2, Kind: "movie", Name: "Low Quality Movie", Slots: []holyarrs.BriefSlot{{State: "in_library"}}},
					{ID: 3, Kind: "movie", Name: "BluRay Movie", Slots: []holyarrs.BriefSlot{{State: "in_library"}}},
					{ID: 4, Kind: "movie", Name: "Protected Movie", Slots: []holyarrs.BriefSlot{{State: "in_library"}}},
					{ID: 5, Kind: "show", Name: "Great Show"},
				},
			})
		case "/api/v1/titles/1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "kind": "movie", "name": "Missing Movie", "year": 2019})
		case "/api/v1/titles/1/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{Versions: []holyarrs.CopyVersion{{ID: 1, IsMain: true, SlotID: 11}}})
		case "/api/v1/titles/2":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 2, "kind": "movie", "name": "Low Quality Movie", "year": 2020})
		case "/api/v1/titles/2/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Files:    []holyarrs.CopyFile{{ID: 20, State: "present", Quality: holyarrs.TitleQuality{Resolution: 480, Source: "sdtv"}}},
				Versions: []holyarrs.CopyVersion{{ID: 2, IsMain: true, SlotID: 22}},
			})
		case "/api/v1/titles/3":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 3, "kind": "movie", "name": "BluRay Movie", "year": 2021})
		case "/api/v1/titles/3/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Files:    []holyarrs.CopyFile{{ID: 30, State: "present", Quality: holyarrs.TitleQuality{Resolution: 720, Source: "bluray"}}},
				Versions: []holyarrs.CopyVersion{{ID: 3, IsMain: true, SlotID: 33}},
			})
		case "/api/v1/titles/4":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 4, "kind": "movie", "name": "Protected Movie", "year": 2022})
		case "/api/v1/titles/4/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Files:    []holyarrs.CopyFile{{ID: 40, Protected: true, State: "present", Quality: holyarrs.TitleQuality{Resolution: 480, Source: "sdtv"}}},
				Versions: []holyarrs.CopyVersion{{ID: 4, IsMain: true, SlotID: 44}},
			})
		case "/api/v1/titles/5/episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes": []holyarrs.EpisodeView{
					{ID: 50, Season: 2, Episode: 3, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 501, State: "wanted"}}},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		HolyArrsTarget:       haSrv.URL,
		HolyArrsToken:        "tok",
		ChannelsURL:          dvrSrv.URL,
		ExcludeSources:       []string{"M3U-Tunarr", "VIRTUAL", "tunarr", "virtual"},
		ScanWindowHours:      48,
		AutoRecordMode:       config.AutoRecordMissingAndUpgrades,
		AutoRecordMaxPerScan: 2,
		AutoRecordMaxPending: 10,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())
	ha := holyarrs.NewClient(haSrv.URL, "tok")
	filter := match.NewSourceFilter(cfg.ExcludeSources)

	m := NewManager(cfg, dvr, cache, ha, filter, nil)
	m.SetNow(func() time.Time { return now })

	res := m.Scan(context.Background())
	if res.Error != "" {
		t.Fatalf("unexpected scan error: %s", res.Error)
	}
	if res.DevicesScanned != 2 {
		t.Fatalf("DevicesScanned = %d, want 2 (Tunarr skipped)", res.DevicesScanned)
	}
	if res.MissingCount != 2 || res.UpgradeCount != 1 {
		t.Fatalf("counts missing=%d upgrade=%d, want 2 and 1: %+v", res.MissingCount, res.UpgradeCount, res.Opportunities)
	}
	// Missing non-FAST (Great Show) must come first, then Missing FAST (Missing Movie), then Upgrade (Low Quality Movie via OTA, NOT Pluto 4K).
	if res.Opportunities[0].TitleName != "Great Show" || res.Opportunities[1].TitleName != "Missing Movie" || res.Opportunities[2].TitleName != "Low Quality Movie" {
		t.Fatalf("unexpected order: %+v", res.Opportunities)
	}
	if res.Opportunities[2].SourceBadge != "OTA" || !m.IsUpgradeJob(res.Opportunities[2].JobID) && res.Opportunities[2].JobID != "" {
		t.Fatalf("upgrade should be OTA and not FAST: %+v", res.Opportunities[2])
	}
	if res.AutoScheduled != 2 || len(scheduled) != 2 {
		t.Fatalf("expected max_per_scan=2 auto-scheduled, got res=%d actual=%d", res.AutoScheduled, len(scheduled))
	}

	// Cancelling an auto-scheduled job dismisses its opportunity key so it won't re-schedule.
	firstJobID := res.Opportunities[0].JobID
	firstKey := res.Opportunities[0].Key
	m.NoteJobCancelled(firstJobID)
	if !m.state.isDismissed(firstKey) {
		t.Fatalf("expected cancelled auto job %q to dismiss key %q", firstJobID, firstKey)
	}
}

func TestDismissGroupScopedByTier(t *testing.T) {
	m := NewManager(config.Config{}, nil, nil, nil, nil, nil)
	m.latest.Opportunities = []Opportunity{
		{Key: "ep:10:S1E1", TitleID: 10, Kind: "missing", IsFAST: false},
		{Key: "ep:10:S1E2", TitleID: 10, Kind: "missing", IsFAST: false},
		{Key: "ep:10:S2E1", TitleID: 10, Kind: "missing", IsFAST: true},
		{Key: "ep:10:S3E1", TitleID: 10, Kind: "upgrade", IsFAST: false},
		{Key: "ep:20:S1E1", TitleID: 20, Kind: "missing", IsFAST: false},
	}
	n := m.DismissGroup(10, "missing", false)
	if n != 2 {
		t.Fatalf("DismissGroup() = %d, want 2", n)
	}
	snap := m.Snapshot()
	if snap.MissingCount != 2 || snap.UpgradeCount != 1 {
		t.Fatalf("counts missing=%d upgrade=%d, want 2 and 1", snap.MissingCount, snap.UpgradeCount)
	}
	if !m.state.isDismissed("ep:10:S1E1") || !m.state.isDismissed("ep:10:S1E2") {
		t.Fatal("expected non-FAST missing episodes of title 10 to be dismissed")
	}
	if m.state.isDismissed("ep:10:S2E1") || m.state.isDismissed("ep:10:S3E1") || m.state.isDismissed("ep:20:S1E1") {
		t.Fatal("DismissGroup touched unrelated tier or title")
	}
}

func TestScanSkipsMidAiringAndTagsTMSDeviceFAST(t *testing.T) {
	now := time.Date(2027, 1, 2, 15, 15, 0, 0, time.UTC)
	var scheduled []channels.NewJobRequest

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_ = json.NewEncoder(w).Encode([]channels.Device{
				{
					DeviceID:     "M3U-FastChannels Pluto TV US",
					FriendlyName: "FastChannels Pluto TV US",
					Channels:     []channels.DeviceChannel{{GuideNumber: "200202"}},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/devices/M3U-FastChannels Pluto TV US/guide":
			_ = json.NewEncoder(w).Encode([]channels.GuideChannelEntry{
				{
					Airings: []channels.Airing{
						{
							Source:        "tms",
							Channel:       "200202",
							Title:         "Law & Order: Special Victims Unit",
							EpisodeTitle:  "In Progress Ep",
							SeasonNumber:  1,
							EpisodeNumber: 1,
							Time:          now.Unix() - 600,
							Duration:      3600,
						},
						{
							Source:        "tms",
							Channel:       "200202",
							Title:         "Law & Order: Special Victims Unit",
							EpisodeTitle:  "Upcoming Ep",
							SeasonNumber:  1,
							EpisodeNumber: 2,
							Time:          now.Unix() + 1800,
							Duration:      3600,
						},
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/jobs/new":
			var req channels.NewJobRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			scheduled = append(scheduled, req)
			_ = json.NewEncoder(w).Encode(channels.Job{ID: "j-upcoming", Name: req.Name, Time: req.Time, Duration: req.Duration, Airing: req.Airing})
		default:
			_ = json.NewEncoder(w).Encode([]any{})
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/titles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"titles": []holyarrs.BriefTitle{
					{ID: 50, Kind: "show", Name: "Law & Order: Special Victims Unit"},
				},
			})
		case "/api/v1/titles/50/episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes": []holyarrs.EpisodeView{
					{ID: 501, Season: 1, Episode: 1, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 1, State: "wanted", FileMissing: true}}},
					{ID: 502, Season: 1, Episode: 2, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 2, State: "wanted", FileMissing: true}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		ChannelsURL:          dvrSrv.URL,
		HolyArrsTarget:       haSrv.URL,
		HolyArrsToken:        "tok",
		ScanWindowHours:      48,
		AutoRecordMode:       config.AutoRecordMissing,
		AutoRecordMaxPerScan: 5,
		AutoRecordMaxPending: 10,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())
	ha := holyarrs.NewClient(haSrv.URL, "tok")
	filter := match.NewSourceFilter(nil)

	m := NewManager(cfg, dvr, cache, ha, filter, nil)
	m.SetNow(func() time.Time { return now })

	res := m.Scan(context.Background())
	if res.Error != "" {
		t.Fatalf("unexpected scan error: %s", res.Error)
	}
	if len(res.Opportunities) != 1 {
		t.Fatalf("expected only future airing opportunity, got %d: %+v", len(res.Opportunities), res.Opportunities)
	}
	opp := res.Opportunities[0]
	if opp.Episode != 2 || opp.SourceBadge != "Pluto" || !opp.IsFAST {
		t.Fatalf("unexpected opportunity: %+v", opp)
	}
	if res.AutoScheduled != 1 || len(scheduled) != 1 || scheduled[0].Airing.EpisodeNumber != 2 {
		t.Fatalf("expected only upcoming episode auto-scheduled, got auto=%d scheduled=%+v", res.AutoScheduled, scheduled)
	}
}

func TestScanSkipsHiddenChannelsAndFailsOverFromCoolingDownChannel(t *testing.T) {
	now := time.Date(2027, 1, 2, 16, 0, 0, 0, time.UTC)
	var scheduled []channels.NewJobRequest

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running"})
		case "/dvr/jobs":
			// 6112 just failed recently -> cooldown must steer S4E4 to 5741.
			_ = json.NewEncoder(w).Encode([]channels.Job{
				{
					ID:        "j-fail-6112",
					Time:      now.Add(-30 * time.Minute).Unix(),
					UpdatedAt: now.Add(-15 * time.Minute).UnixMilli(),
					Duration:  3600,
					Channels:  []string{"6112"},
					Failed:    true,
					Error:     "403 Forbidden",
					Airing:    channels.Airing{Channel: "6112"},
				},
			})
		case "/devices":
			_ = json.NewEncoder(w).Encode([]channels.Device{
				{
					DeviceID:     "TVE-Philo",
					FriendlyName: "Philo",
					Channels: []channels.DeviceChannel{
						{GuideNumber: "6112"},
						{GuideNumber: "6199", Hidden: true},
					},
				},
				{
					DeviceID:     "M3U-ADBTuner",
					FriendlyName: "ADBTuner",
					Channels:     []channels.DeviceChannel{{GuideNumber: "5741"}},
				},
			})
		case "/devices/TVE-Philo/guide":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"Channel": map[string]any{"Number": "6112", "Name": "DESTINATION-AMERICA"},
					"Airings": []channels.Airing{
						{Title: "BBQ Pitmasters", SeasonNumber: 4, EpisodeNumber: 4, Categories: []string{"Episode"}, Source: "tms", Channel: "6112", Time: now.Add(time.Hour).Unix(), Duration: 3600, Tags: []string{"HD 1080i"}},
					},
				},
				{
					"Channel": map[string]any{"Number": "6199", "Name": "HIDDEN-CH", "Hidden": true},
					"Airings": []channels.Airing{
						{Title: "BBQ Pitmasters", SeasonNumber: 4, EpisodeNumber: 5, Categories: []string{"Episode"}, Source: "tms", Channel: "6199", Time: now.Add(2 * time.Hour).Unix(), Duration: 3600, Tags: []string{"HD 1080i"}},
					},
				},
			})
		case "/devices/M3U-ADBTuner/guide":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{
					"Channel": map[string]any{"Number": "5741", "Name": "Destination America"},
					"Airings": []channels.Airing{
						{Title: "BBQ Pitmasters", SeasonNumber: 4, EpisodeNumber: 4, Categories: []string{"Episode"}, Source: "xmltv:ADBTuner", Channel: "5741", Time: now.Add(time.Hour).Unix(), Duration: 3600, Tags: []string{"HD 720p"}},
					},
				},
			})
		case "/dvr/jobs/new":
			var req channels.NewJobRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			scheduled = append(scheduled, req)
			_ = json.NewEncoder(w).Encode(channels.Job{ID: "j-ok", Name: req.Name, Time: req.Time, Duration: req.Duration, Airing: req.Airing})
		default:
			_ = json.NewEncoder(w).Encode([]any{})
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/titles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"titles": []holyarrs.BriefTitle{
					{ID: 77, Kind: "show", Name: "BBQ Pitmasters"},
				},
			})
		case "/api/v1/titles/77/episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes": []holyarrs.EpisodeView{
					{ID: 704, Season: 4, Episode: 4, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 4, State: "wanted", FileMissing: true}}},
					{ID: 705, Season: 4, Episode: 5, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 5, State: "wanted", FileMissing: true}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		ChannelsURL:          dvrSrv.URL,
		HolyArrsTarget:       haSrv.URL,
		HolyArrsToken:        "tok",
		ScanWindowHours:      48,
		AutoRecordMode:       config.AutoRecordMissing,
		AutoRecordMaxPerScan: 5,
		AutoRecordMaxPending: 10,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())
	ha := holyarrs.NewClient(haSrv.URL, "tok")
	filter := match.NewSourceFilter(nil)

	m := NewManager(cfg, dvr, cache, ha, filter, nil)
	m.SetNow(func() time.Time { return now })

	res := m.Scan(context.Background())
	if res.Error != "" {
		t.Fatalf("unexpected scan error: %s", res.Error)
	}
	if len(res.Opportunities) != 1 {
		t.Fatalf("expected only S4E4 opportunity (hidden S4E5 skipped), got %d: %+v", len(res.Opportunities), res.Opportunities)
	}
	if res.Opportunities[0].Channel != "5741" {
		t.Fatalf("expected failover to ch 5741 from cooling-down 6112, got %+v", res.Opportunities[0])
	}
	if len(scheduled) != 1 || scheduled[0].Channels[0] != "5741" {
		t.Fatalf("expected auto-schedule on ch 5741, got %+v", scheduled)
	}
}

func TestScanRespectsKeepUpToDate(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }
	now := time.Date(2027, 1, 2, 16, 0, 0, 0, time.UTC)
	var scheduled []channels.NewJobRequest

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running"})
		case "/devices":
			_ = json.NewEncoder(w).Encode([]channels.Device{
				{DeviceID: "10C06D6C", FriendlyName: "OTA", Channels: []channels.DeviceChannel{{GuideNumber: "5.1"}}},
			})
		case "/devices/10C06D6C/guide":
			_ = json.NewEncoder(w).Encode([]channels.GuideChannelEntry{
				{
					Airings: []channels.Airing{
						{Title: "Paused Movie", ReleaseYear: 2021, Categories: []string{"Movie"}, Source: "tms", Channel: "5.1", Time: now.Add(time.Hour).Unix(), Duration: 7200},
						{Title: "Unkept Version Movie", ReleaseYear: 2022, Categories: []string{"Movie"}, Source: "tms", Channel: "5.1", Time: now.Add(2 * time.Hour).Unix(), Duration: 7200},
						{Title: "Look Only Movie", ReleaseYear: 2023, Categories: []string{"Movie"}, Source: "tms", Channel: "5.1", Time: now.Add(3 * time.Hour).Unix(), Duration: 7200},
						{Title: "Paused Show", SeasonNumber: 1, EpisodeNumber: 1, Categories: []string{"Episode"}, Source: "tms", Channel: "5.1", Time: now.Add(time.Hour).Unix(), Duration: 3600},
						{Title: "Mixed Show", SeasonNumber: 1, EpisodeNumber: 1, Categories: []string{"Episode"}, Source: "tms", Channel: "5.1", Time: now.Add(time.Hour).Unix(), Duration: 3600},
						{Title: "Mixed Show", SeasonNumber: 1, EpisodeNumber: 2, Categories: []string{"Episode"}, Source: "tms", Channel: "5.1", Time: now.Add(2 * time.Hour).Unix(), Duration: 3600},
						{Title: "Mixed Show", SeasonNumber: 1, EpisodeNumber: 3, Categories: []string{"Episode"}, Source: "tms", Channel: "5.1", Time: now.Add(3 * time.Hour).Unix(), Duration: 3600},
						{Title: "Mixed Show", SeasonNumber: 1, EpisodeNumber: 4, Categories: []string{"Episode"}, Source: "tms", Channel: "5.1", Time: now.Add(4 * time.Hour).Unix(), Duration: 3600},
					},
				},
			})
		case "/dvr/jobs/new":
			var req channels.NewJobRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			scheduled = append(scheduled, req)
			_ = json.NewEncoder(w).Encode(channels.Job{ID: fmt.Sprintf("j-%d", len(scheduled)), Name: req.Name, Time: req.Time, Duration: req.Duration, Airing: req.Airing})
		default:
			_ = json.NewEncoder(w).Encode([]any{})
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/titles":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"titles": []holyarrs.BriefTitle{
					{ID: 1, Kind: "movie", Name: "Paused Movie", Slots: []holyarrs.BriefSlot{{State: "wanted"}}},
					{ID: 2, Kind: "movie", Name: "Unkept Version Movie", Slots: []holyarrs.BriefSlot{{State: "wanted"}}},
					{ID: 3, Kind: "movie", Name: "Look Only Movie", Slots: []holyarrs.BriefSlot{{State: "wanted"}}},
					{ID: 4, Kind: "show", Name: "Paused Show"},
					{ID: 5, Kind: "show", Name: "Mixed Show"},
				},
			})
		case "/api/v1/titles/1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "kind": "movie", "name": "Paused Movie", "year": 2021, "keep_up_to_date": false})
		case "/api/v1/titles/2":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 2, "kind": "movie", "name": "Unkept Version Movie", "year": 2022, "keep_up_to_date": true})
		case "/api/v1/titles/2/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Versions: []holyarrs.CopyVersion{{ID: 20, Main: true, SlotID: 21, KeepUpToDate: boolPtr(false)}},
			})
		case "/api/v1/titles/3":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 3, "kind": "movie", "name": "Look Only Movie", "year": 2023, "keep_up_to_date": true})
		case "/api/v1/titles/3/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Versions: []holyarrs.CopyVersion{{ID: 30, Main: true, SlotID: 31, KeepUpToDate: boolPtr(true), LookOnly: true}},
			})
		case "/api/v1/titles/4":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 4, "kind": "show", "name": "Paused Show", "keep_up_to_date": false})
		case "/api/v1/titles/4/episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes": []holyarrs.EpisodeView{
					{ID: 401, Season: 1, Episode: 1, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 41, State: "wanted"}}},
				},
			})
		case "/api/v1/titles/5":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 5, "kind": "show", "name": "Mixed Show", "keep_up_to_date": true})
		case "/api/v1/titles/5/episodes":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes": []holyarrs.EpisodeView{
					{ID: 501, Season: 1, Episode: 1, KeepUpToDate: false, Slots: []holyarrs.EpisodeSlot{{ID: 51, State: "wanted"}}},
					{ID: 502, Season: 1, Episode: 2, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 52, State: "wanted"}}},
					{ID: 503, Season: 1, Episode: 3, KeepUpToDate: true, Slots: []holyarrs.EpisodeSlot{{ID: 53, State: "wanted", KeepUpToDate: boolPtr(false)}}},
					{ID: 504, Season: 1, Episode: 4, KeepUpToDate: false, Slots: []holyarrs.EpisodeSlot{{ID: 54, State: "wanted", KeepUpToDate: boolPtr(true)}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		ChannelsURL:          dvrSrv.URL,
		HolyArrsTarget:       haSrv.URL,
		HolyArrsToken:        "tok",
		ScanWindowHours:      48,
		AutoRecordMode:       config.AutoRecordMissingAndUpgrades,
		AutoRecordMaxPerScan: 10,
		AutoRecordMaxPending: 10,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())
	ha := holyarrs.NewClient(haSrv.URL, "tok")
	filter := match.NewSourceFilter(nil)

	m := NewManager(cfg, dvr, cache, ha, filter, nil)
	m.SetNow(func() time.Time { return now })

	res := m.Scan(context.Background())
	if res.Error != "" {
		t.Fatalf("unexpected scan error: %s", res.Error)
	}
	if len(res.Opportunities) != 2 {
		t.Fatalf("expected 2 kept opportunities (S1E2, S1E4), got %d: %+v", len(res.Opportunities), res.Opportunities)
	}
	if res.Opportunities[0].Episode != 2 || res.Opportunities[1].Episode != 4 {
		t.Fatalf("unexpected episodes: %+v", res.Opportunities)
	}
	if res.AutoScheduled != 2 || len(scheduled) != 2 {
		t.Fatalf("expected 2 auto-scheduled jobs, got res=%d actual=%d", res.AutoScheduled, len(scheduled))
	}
}

func TestIndexRecordedIgnoresCancelled(t *testing.T) {
	snap := channels.Snapshot{
		Files: []channels.DVRFile{
			{
				ID:        "f-cancel",
				Completed: true,
				Cancelled: true,
				Airing:    channels.Airing{Title: "SVU", SeasonNumber: 13, EpisodeNumber: 23, Categories: []string{"Episode"}},
			},
			{
				ID:        "f-ok",
				Completed: true,
				Airing:    channels.Airing{Title: "SVU", SeasonNumber: 13, EpisodeNumber: 22, Categories: []string{"Episode"}},
			},
		},
	}
	got := indexRecorded(snap)
	if _, exists := got[airingMatchKey("show", "SVU", 0, 13, 23)]; exists {
		t.Fatalf("cancelled recording should be ignored by indexRecorded: %+v", got)
	}
	if id := got[airingMatchKey("show", "SVU", 0, 13, 22)]; id != "f-ok" {
		t.Fatalf("expected valid recording f-ok, got %q", id)
	}
}
