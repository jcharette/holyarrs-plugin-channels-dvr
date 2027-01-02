package importer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
)

func TestSafeFilePathRejectsTraversal(t *testing.T) {
	root := t.TempDir()
	good := filepath.Join(root, "TV", "Show.mpg")
	if err := os.MkdirAll(filepath.Dir(good), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(good, []byte("video"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, sz, err := SafeFilePath(root, "TV/Show.mpg"); err != nil || sz != 5 {
		t.Fatalf("expected valid file, got sz=%d err=%v", sz, err)
	}
	if _, _, err := SafeFilePath(root, "../outside.mpg"); err == nil {
		t.Fatal("expected traversal rejection")
	}
}

func TestAutoImportComskipGateAndExistingGuard(t *testing.T) {
	dvrRoot := t.TempDir()
	for _, rel := range []string{"Movies/NewMovie.mpg", "Movies/OwnedMovie.mpg", "TV/SportsGame.mpg"} {
		full := filepath.Join(dvrRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("mpegdata"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var imported []holyarrs.ManualImportItem
	activity := map[string]string{}
	dvrFiles := []channels.DVRFile{
		{
			ID:        "f-new",
			Path:      "Movies/NewMovie.mpg",
			Completed: true,
			Processed: true, // Channels DVR sets Processed=true before Comskip finishes
			Airing:    channels.Airing{Title: "New Movie (2024)", ReleaseYear: 2024, Categories: []string{"Movie"}},
		},
		{
			ID:                     "f-owned",
			Path:                   "Movies/OwnedMovie.mpg",
			Completed:              true,
			Processed:              true,
			CommercialDetectSource: "enhancedv2",
			Airing:                 channels.Airing{Title: "Owned Movie (2020)", ReleaseYear: 2020, Categories: []string{"Movie"}},
		},
		{
			ID:                     "f-sport",
			Path:                   "TV/SportsGame.mpg",
			Completed:              true,
			Processed:              true,
			CommercialDetectSource: "enhancedv2",
			Airing:                 channels.Airing{Title: "Boston Celtics", Categories: []string{"Sports", "Sports event"}},
		},
	}

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running", Activity: activity})
		case "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(channels.Lineups{})
		case "/dvr/jobs":
			_ = json.NewEncoder(w).Encode([]channels.Job{})
		case "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]channels.Rule{})
		case "/dvr/files":
			_ = json.NewEncoder(w).Encode(dvrFiles)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/search":
			q := r.URL.Query().Get("q")
			if q == "New Movie (2024)" {
				_ = json.NewEncoder(w).Encode(map[string]any{"titles": []map[string]any{{"id": 10, "kind": "movie", "name": "New Movie", "year": 2024}}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"titles": []map[string]any{{"id": 20, "kind": "movie", "name": "Owned Movie", "year": 2020}}})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/10/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{Versions: []holyarrs.CopyVersion{{ID: 1, IsMain: true, SlotID: 101}}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/20/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Files:    []holyarrs.CopyFile{{ID: 5, State: "present", Quality: holyarrs.TitleQuality{Resolution: 1080, Source: "bluray"}}},
				Versions: []holyarrs.CopyVersion{{ID: 2, IsMain: true, SlotID: 202}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/manual-import":
			var body struct {
				Items []holyarrs.ManualImportItem `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			imported = append(imported, body.Items...)
			_ = json.NewEncoder(w).Encode(holyarrs.ManualImportResponse{
				Placed:  len(body.Items),
				Results: []holyarrs.ManualImportResult{{Path: body.Items[0].Path, Outcome: "placed", Target: "Movies/New Movie (2024)/New Movie.mpg"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		HolyArrsTarget:    haSrv.URL,
		HolyArrsToken:     "tok",
		DVRFolder:         dvrRoot,
		ChannelsURL:       dvrSrv.URL,
		AutoImportEnabled: true,
		WaitForComskip:    true,
		ComskipTimeoutMin: 30,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())

	m := NewManager(cfg, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	baseTime := time.Unix(1700000000, 0)
	m.SetNow(func() time.Time { return baseTime })

	// First sync: f-new waits for Comskip, f-owned skipped, f-sport skipped.
	m.Sync(context.Background())
	if len(imported) != 0 {
		t.Fatalf("expected 0 imports while waiting Comskip, got %d", len(imported))
	}
	if r, _ := m.state.get("f-new"); r.Status != StatusWaitingComskip {
		t.Fatalf("f-new status = %q, want waiting_comskip", r.Status)
	}
	if r, _ := m.state.get("f-owned"); r.Status != StatusSkippedExisting {
		t.Fatalf("f-owned status = %q, want skipped_existing", r.Status)
	}
	if r, _ := m.state.get("f-sport"); r.Status != StatusSkippedSports {
		t.Fatalf("f-sport status = %q, want skipped_sports", r.Status)
	}

	// Active Comskip/avprocessor job still blocks import even if CommercialDetectSource is set.
	dvrFiles[0].CommercialDetectSource = "enhancedv2"
	activity = map[string]string{"4-comskip-detect-0-filef-new": "Detecting commercials"}
	cache.Refresh(context.Background())
	m.Sync(context.Background())
	if len(imported) != 0 {
		t.Fatalf("expected 0 imports while Comskip activity is active, got %d", len(imported))
	}

	// Clear activity and sync again: f-new imports with mode=copy, replace=false.
	activity = map[string]string{}
	cache.Refresh(context.Background())
	m.Sync(context.Background())
	if len(imported) != 1 || imported[0].Mode != "copy" || imported[0].Replace || imported[0].SlotID != 101 {
		t.Fatalf("unexpected import call: %+v", imported)
	}
	if r, _ := m.state.get("f-new"); r.Status != StatusImported {
		t.Fatalf("f-new status = %q, want imported", r.Status)
	}
}

func TestTrackedUpgradeAutoImportSafetyChecks(t *testing.T) {
	dvrRoot := t.TempDir()
	for _, rel := range []string{"Movies/UpgradeOK.mpg", "Movies/Protected.mpg"} {
		full := filepath.Join(dvrRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("mpegdata"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	var imported []holyarrs.ManualImportItem
	dvrFiles := []channels.DVRFile{
		{
			ID:                     "f-up",
			JobID:                  "job-up",
			Path:                   "Movies/UpgradeOK.mpg",
			Completed:              true,
			Processed:              true,
			CommercialDetectSource: "enhancedv2",
			Airing:                 channels.Airing{Source: "tms", Channel: "5.1", Title: "Upgrade OK (2020)", ReleaseYear: 2020, Categories: []string{"Movie"}, Tags: []string{"HD", "1080i"}},
		},
		{
			ID:                     "f-prot",
			JobID:                  "job-prot",
			Path:                   "Movies/Protected.mpg",
			Completed:              true,
			Processed:              true,
			CommercialDetectSource: "enhancedv2",
			Airing:                 channels.Airing{Source: "tms", Channel: "5.1", Title: "Protected (2020)", ReleaseYear: 2020, Categories: []string{"Movie"}, Tags: []string{"HD", "1080i"}},
		},
	}

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running"})
		case "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(channels.Lineups{})
		case "/dvr/jobs":
			_ = json.NewEncoder(w).Encode([]channels.Job{})
		case "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]channels.Rule{})
		case "/dvr/files":
			_ = json.NewEncoder(w).Encode(dvrFiles)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/search":
			if r.URL.Query().Get("q") == "Upgrade OK (2020)" {
				_ = json.NewEncoder(w).Encode(map[string]any{"titles": []map[string]any{{"id": 100, "kind": "movie", "name": "Upgrade OK", "year": 2020}}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"titles": []map[string]any{{"id": 200, "kind": "movie", "name": "Protected", "year": 2020}}})
			}
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/100/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Files:    []holyarrs.CopyFile{{ID: 1, State: "present", Quality: holyarrs.TitleQuality{Resolution: 480, Source: "sdtv"}}},
				Versions: []holyarrs.CopyVersion{{ID: 1, IsMain: true, SlotID: 1001}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/200/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{
				Files:    []holyarrs.CopyFile{{ID: 2, Protected: true, State: "present", Quality: holyarrs.TitleQuality{Resolution: 480, Source: "sdtv"}}},
				Versions: []holyarrs.CopyVersion{{ID: 2, IsMain: true, SlotID: 2002}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/manual-import":
			var body struct {
				Items []holyarrs.ManualImportItem `json:"items"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			imported = append(imported, body.Items...)
			_ = json.NewEncoder(w).Encode(holyarrs.ManualImportResponse{
				Placed:  len(body.Items),
				Results: []holyarrs.ManualImportResult{{Path: body.Items[0].Path, Outcome: "placed", Target: "Movies/Upgrade OK (2020)/Upgrade OK.mpg"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		HolyArrsTarget:    haSrv.URL,
		HolyArrsToken:     "tok",
		DVRFolder:         dvrRoot,
		ChannelsURL:       dvrSrv.URL,
		AutoImportEnabled: true,
		WaitForComskip:    true,
		ComskipTimeoutMin: 30,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())

	m := NewManager(cfg, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	m.SetUpgradeCheck(func(jobID string) bool { return jobID == "job-up" || jobID == "job-prot" })
	m.Sync(context.Background())

	if len(imported) != 1 || !imported[0].Replace || imported[0].SlotID != 1001 {
		t.Fatalf("expected single replace=true import for f-up, got %+v", imported)
	}
	if r, _ := m.state.get("f-up"); r.Status != StatusImported {
		t.Fatalf("f-up status = %q, want imported", r.Status)
	}
	if r, _ := m.state.get("f-prot"); r.Status != StatusSkippedExisting {
		t.Fatalf("f-prot status = %q, want skipped_existing", r.Status)
	}
}

func TestWatchSyncAndGuardedAutoCleanup(t *testing.T) {
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	var watchedCalls, deletedCalls []string
	libPresent := map[int64]bool{10: true, 20: true, 30: false, 40: true}

	dvrFiles := []channels.DVRFile{
		{ID: "f-movie-w", Path: "M1.mpg", Completed: true, Airing: channels.Airing{Title: "Movie One", Categories: []string{"Movie"}}},
		{ID: "f-movie-fav", Path: "M2.mpg", Completed: true, Favorited: true, Airing: channels.Airing{Title: "Movie Fav", Categories: []string{"Movie"}}},
		{ID: "f-movie-gone", Path: "M3.mpg", Completed: true, Airing: channels.Airing{Title: "Movie Gone", Categories: []string{"Movie"}}},
		{ID: "f-show", Path: "S1.mpg", Completed: true, Airing: channels.Airing{Title: "Show One", SeasonNumber: 1, EpisodeNumber: 1, Categories: []string{"Series"}}},
	}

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
			_ = json.NewEncoder(w).Encode(dvrFiles)
		case r.Method == http.MethodPut:
			watchedCalls = append(watchedCalls, r.URL.Path)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodDelete:
			deletedCalls = append(deletedCalls, r.URL.Path)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/library/watched-by-anyone":
			_ = json.NewEncoder(w).Encode(holyarrs.AnyoneWatched{Enabled: true, Titles: []int64{10, 40}})
		case "/api/v1/titles/10/copies":
			if libPresent[10] {
				_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{Files: []holyarrs.CopyFile{{ID: 1, State: "present"}}})
			} else {
				_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{})
			}
		case "/api/v1/titles/20/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{Files: []holyarrs.CopyFile{{ID: 2, State: "present"}}})
		case "/api/v1/titles/30/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{})
		case "/api/v1/titles/40/episodes":
			fid := int64(4)
			_ = json.NewEncoder(w).Encode(map[string]any{"episodes": []holyarrs.EpisodeView{{Season: 1, Episode: 1, Slots: []holyarrs.EpisodeSlot{{FileID: &fid}}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		HolyArrsTarget:       haSrv.URL,
		HolyArrsToken:        "tok",
		ChannelsURL:          dvrSrv.URL,
		SyncWatchedToDVR:     true,
		AutoCleanupMode:      config.AutoCleanupImportedAndWatched,
		AutoCleanupAfterDays: 7,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())

	m := NewManager(cfg, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	m.SetNow(func() time.Time { return now })
	old := now.Add(-10 * 24 * time.Hour)
	m.state.put(Record{FileID: "f-movie-w", Status: StatusImported, TitleID: 10, TitleKind: "movie", TitleName: "Movie One", ImportedAt: old, UpdatedAt: old})
	m.state.put(Record{FileID: "f-movie-fav", Status: StatusImported, TitleID: 20, TitleKind: "movie", TitleName: "Movie Fav", ImportedAt: old, UpdatedAt: old})
	m.state.put(Record{FileID: "f-movie-gone", Status: StatusImported, TitleID: 30, TitleKind: "movie", TitleName: "Movie Gone", ImportedAt: old, UpdatedAt: old})
	m.state.put(Record{FileID: "f-show", Status: StatusImported, TitleID: 40, TitleKind: "show", TitleName: "Show One", Season: 1, Episode: 1, ImportedAt: old, UpdatedAt: old})

	m.Sync(context.Background())

	// Only f-movie-w (watched movie, not favorited, verified present) should be synced and trashed.
	if len(watchedCalls) != 1 || watchedCalls[0] != "/dvr/files/f-movie-w/watch" {
		t.Fatalf("watchedCalls = %v, want [/dvr/files/f-movie-w/watch]", watchedCalls)
	}
	if len(deletedCalls) != 1 || deletedCalls[0] != "/dvr/files/f-movie-w" {
		t.Fatalf("deletedCalls = %v, want [/dvr/files/f-movie-w]", deletedCalls)
	}

	// Manual actions work directly.
	if err := m.SetWatchedDVR(context.Background(), "f-show", false); err != nil {
		t.Fatalf("SetWatchedDVR error: %v", err)
	}
	if err := m.DeleteFromDVR(context.Background(), "f-show"); err != nil {
		t.Fatalf("DeleteFromDVR error: %v", err)
	}
}

func TestPostImportWebhookAndRedetect(t *testing.T) {
	dvrRoot := t.TempDir()
	full := filepath.Join(dvrRoot, "M.mpg")
	if err := os.WriteFile(full, []byte("vid"), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotPayload WebhookPayload
	webhookStatus := http.StatusOK
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotPayload)
		w.WriteHeader(webhookStatus)
	}))
	defer hookSrv.Close()

	var redetectPath string
	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/files/f-hook/comskip":
			redetectPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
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
			_ = json.NewEncoder(w).Encode([]channels.DVRFile{{
				ID:                     "f-hook",
				Path:                   "M.mpg",
				Completed:              true,
				Duration:               3600,
				CommercialDetectSource: "enhancedv2",
				Commercials:            []float64{600, 720},
				Airing:                 channels.Airing{Title: "Hook Film", Categories: []string{"Movie"}},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/50":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleSummary{ID: 50, Kind: "movie", Name: "Hook Film"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/50/copies":
			_ = json.NewEncoder(w).Encode(holyarrs.TitleCopies{Versions: []holyarrs.CopyVersion{{ID: 1, IsMain: true, SlotID: 501}}})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/manual-import":
			_ = json.NewEncoder(w).Encode(holyarrs.ManualImportResponse{
				Placed:  1,
				Results: []holyarrs.ManualImportResult{{Path: full, Outcome: "placed", Target: "Movies/Hook Film/Hook Film.mpg"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		HolyArrsTarget:       haSrv.URL,
		HolyArrsToken:        "tok",
		DVRFolder:            dvrRoot,
		ChannelsURL:          dvrSrv.URL,
		PostImportWebhookURL: hookSrv.URL,
	}
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())

	m := NewManager(cfg, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	if !m.WebhookConfigured() {
		t.Fatal("expected WebhookConfigured() == true")
	}

	// Webhook failure must NOT fail the import.
	webhookStatus = http.StatusInternalServerError
	rec, err := m.ManualTrigger(context.Background(), "f-hook", 50, 0, 0, false)
	if err != nil || rec.Status != StatusImported {
		t.Fatalf("import failed despite best-effort webhook: rec=%+v err=%v", rec, err)
	}
	if gotPayload.Event != "recording.imported" || len(gotPayload.Commercials) != 1 || gotPayload.EDL == "" || gotPayload.FFMeta == "" {
		t.Fatalf("unexpected webhook payload: %+v", gotPayload)
	}

	// Manual webhook retry succeeds on 200.
	webhookStatus = http.StatusOK
	if err := m.SendWebhook(context.Background(), "f-hook"); err != nil {
		t.Fatalf("SendWebhook error: %v", err)
	}

	// Re-detect commercial trigger hits the expected endpoint.
	if err := m.RedetectCommercials(context.Background(), "f-hook"); err != nil || redetectPath != "/dvr/files/f-hook/comskip" {
		t.Fatalf("RedetectCommercials: path=%q err=%v", redetectPath, err)
	}
}

func TestSyncLargeLibraryCachingDeduplicationAndAutoImportOff(t *testing.T) {
	dvrRoot := t.TempDir()
	dvrFiles := make([]channels.DVRFile, 0, 700)
	for showIdx := 1; showIdx <= 20; showIdx++ {
		title := "Show " + strconv.Itoa(showIdx)
		for ep := 1; ep <= 35; ep++ {
			rel := filepath.ToSlash(filepath.Join("TV", "show"+strconv.Itoa(showIdx)+"_ep"+strconv.Itoa(ep)+".mpg"))
			full := filepath.Join(dvrRoot, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("mpeg"), 0o644); err != nil {
				t.Fatal(err)
			}
			dvrFiles = append(dvrFiles, channels.DVRFile{
				ID:                     "f-" + strconv.Itoa(showIdx) + "-" + strconv.Itoa(ep),
				Path:                   rel,
				Completed:              true,
				Processed:              true,
				CommercialDetectSource: "enhancedv2",
				Airing: channels.Airing{
					Title:         title,
					SeasonNumber:  1,
					EpisodeNumber: ep,
					Categories:    []string{"Series"},
				},
			})
		}
	}

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running"})
		case "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(channels.Lineups{})
		case "/dvr/jobs":
			_ = json.NewEncoder(w).Encode([]channels.Job{})
		case "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]channels.Rule{})
		case "/dvr/files":
			_ = json.NewEncoder(w).Encode(dvrFiles)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	var apiCalls atomic.Int64
	var searchCalls atomic.Int64
	var epCalls atomic.Int64
	var return429 atomic.Bool

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		if return429.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/watched-by-anyone":
			_ = json.NewEncoder(w).Encode(holyarrs.AnyoneWatched{Enabled: false})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/library/search":
			searchCalls.Add(1)
			q := r.URL.Query().Get("q")
			id := int64(100)
			if len(q) > 5 {
				if n, err := strconv.Atoi(q[5:]); err == nil {
					id = int64(n)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"titles": []map[string]any{{"id": id, "kind": "show", "name": q}}})
		case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/v1/titles/"):
			epCalls.Add(1)
			fid := int64(1)
			eps := make([]holyarrs.EpisodeView, 0, 35)
			for ep := 1; ep <= 35; ep++ {
				eps = append(eps, holyarrs.EpisodeView{
					Season:  1,
					Episode: ep,
					Slots:   []holyarrs.EpisodeSlot{{ID: int64(ep), FileID: &fid}},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"episodes": eps})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	baseNow := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())

	// 1. Auto-import OFF: background Sync() makes 0 HolyArrs calls.
	cfgOff := config.Config{
		HolyArrsTarget:    haSrv.URL,
		HolyArrsToken:     "tok",
		DVRFolder:         dvrRoot,
		ChannelsURL:       dvrSrv.URL,
		AutoImportEnabled: false,
		WaitForComskip:    true,
		ComskipTimeoutMin: 30,
	}
	mOff := NewManager(cfgOff, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	mOff.SetNow(func() time.Time { return baseNow })
	mOff.Sync(context.Background())
	mOff.Sync(context.Background())
	if got := apiCalls.Load(); got != 0 {
		t.Fatalf("AutoImportEnabled=false Sync() made %d HolyArrs calls, want 0", got)
	}

	// SyncForPage() checks all 700 episodes (20 shows * 35 eps) using only 20 searches + 20 episode calls + 1 watched call.
	mOff.SyncForPage(context.Background())
	if s, e := searchCalls.Load(), epCalls.Load(); s != 20 || e != 20 {
		t.Fatalf("SyncForPage() calls: searches=%d epCalls=%d, want 20/20", s, e)
	}
	if total := apiCalls.Load(); total > maxLookupsPerPass+5 {
		t.Fatalf("SyncForPage() total API calls = %d, exceeded cap", total)
	}

	// Repeat SyncForPage() after debounce makes 0 repeat search/episode calls.
	apiCalls.Store(0)
	searchCalls.Store(0)
	epCalls.Store(0)
	mOff.SetNow(func() time.Time { return baseNow.Add(2 * time.Minute) })
	mOff.SyncForPage(context.Background())
	if searchCalls.Load() != 0 || epCalls.Load() != 0 {
		t.Fatalf("repeat SyncForPage() made %d searches / %d epCalls, want 0/0", searchCalls.Load(), epCalls.Load())
	}

	// 2. Advance past 24h recheck interval: rechecks cleanly.
	mOff.SetNow(func() time.Time { return baseNow.Add(25 * time.Hour) })
	mOff.SyncForPage(context.Background())
	if s, e := searchCalls.Load(), epCalls.Load(); s != 20 || e != 20 {
		t.Fatalf("25h recheck calls: searches=%d epCalls=%d, want 20/20", s, e)
	}

	// 3. Auto-import ON: 429 aborts cleanly without marking untouched recordings failed/needs_match.
	cfgOn := cfgOff
	cfgOn.AutoImportEnabled = true
	mOn := NewManager(cfgOn, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	mOn.SetNow(func() time.Time { return baseNow })
	return429.Store(true)
	mOn.Sync(context.Background())
	if rec, ok := mOn.state.get("f-1-1"); ok && (rec.Status == StatusNeedsMatch || rec.Status == StatusFailed) {
		t.Fatalf("HTTP 429 should abort pass without marking recording %q, got %q", rec.FileID, rec.Status)
	}

	// Clear 429: Sync() checks all 700 recordings in 40 cached API calls, then 0 on subsequent Sync().
	return429.Store(false)
	searchCalls.Store(0)
	epCalls.Store(0)
	mOn.Sync(context.Background())
	if s, e := searchCalls.Load(), epCalls.Load(); s != 20 || e != 20 {
		t.Fatalf("AutoImportEnabled=true first Sync(): searches=%d epCalls=%d, want 20/20", s, e)
	}
	searchCalls.Store(0)
	epCalls.Store(0)
	mOn.SetNow(func() time.Time { return baseNow.Add(time.Minute) })
	mOn.Sync(context.Background())
	if s, e := searchCalls.Load(), epCalls.Load(); s != 0 || e != 0 {
		t.Fatalf("AutoImportEnabled=true second Sync() 1m later: searches=%d epCalls=%d, want 0/0", s, e)
	}
}

func TestCorruptedRecordingStatusAndGuardedCleanup(t *testing.T) {
	now := time.Date(2027, 1, 2, 16, 0, 0, 0, time.UTC)
	dvrFiles := []channels.DVRFile{
		{ID: "f-auto", JobID: "job-auto", Completed: true, Corrupted: true, CreatedAt: now.Unix(), Airing: channels.Airing{Title: "SVU", SeasonNumber: 13, EpisodeNumber: 20, Categories: []string{"Episode"}}},
		{ID: "f-manual", JobID: "job-manual", Completed: true, Corrupted: true, CreatedAt: now.Unix(), Airing: channels.Airing{Title: "Manual Show", SeasonNumber: 1, EpisodeNumber: 1, Categories: []string{"Episode"}}},
		{ID: "f-fav", JobID: "job-fav", Completed: true, Corrupted: true, Favorited: true, CreatedAt: now.Unix(), Airing: channels.Airing{Title: "Fav Show", SeasonNumber: 1, EpisodeNumber: 2, Categories: []string{"Episode"}}},
		{ID: "f-sports", JobID: "job-sports", Completed: true, Corrupted: true, CreatedAt: now.Unix(), Airing: channels.Airing{Title: "Big Game", Categories: []string{"Sports"}}},
	}

	var deleted []string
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
			_ = json.NewEncoder(w).Encode(dvrFiles)
		case r.Method == http.MethodDelete:
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/library/watched-by-anyone" {
			_ = json.NewEncoder(w).Encode(holyarrs.AnyoneWatched{})
			return
		}
		t.Fatalf("corrupted recordings should never trigger library API calls: %s", r.URL.Path)
	}))
	defer haSrv.Close()

	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())

	// With auto_cleanup_mode == off, nothing is trashed but status is visible.
	cfgOff := config.Config{
		HolyArrsTarget:    haSrv.URL,
		HolyArrsToken:     "tok",
		ChannelsURL:       dvrSrv.URL,
		AutoImportEnabled: true,
		AutoCleanupMode:   config.AutoCleanupOff,
	}
	mOff := NewManager(cfgOff, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	mOff.SetNow(func() time.Time { return now })
	mOff.SetAutoJobCheck(func(jobID string) bool { return jobID != "job-manual" })
	mOff.Sync(context.Background())
	if len(deleted) != 0 {
		t.Fatalf("expected 0 deletions when AutoCleanupMode=off, got %v", deleted)
	}
	for _, rv := range mOff.List() {
		if rv.Status != StatusCorrupted {
			t.Fatalf("file %s status = %q, want %q", rv.FileID, rv.Status, StatusCorrupted)
		}
	}

	// With auto_cleanup_mode enabled, only f-auto (non-favorited, non-sports, auto-scheduled) is trashed.
	cfgOn := cfgOff
	cfgOn.AutoCleanupMode = config.AutoCleanupImported
	cfgOn.AutoCleanupAfterDays = 7
	mOn := NewManager(cfgOn, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	mOn.SetNow(func() time.Time { return now })
	mOn.SetAutoJobCheck(func(jobID string) bool { return jobID != "job-manual" })
	mOn.Sync(context.Background())
	if len(deleted) != 1 || deleted[0] != "/dvr/files/f-auto" {
		t.Fatalf("expected only /dvr/files/f-auto trashed, got %v", deleted)
	}
}

func TestCancelledRecordingSkippedAndGuardedCleanup(t *testing.T) {
	now := time.Date(2027, 1, 2, 16, 0, 0, 0, time.UTC)
	dvrFiles := []channels.DVRFile{
		{ID: "f-cancel-auto", JobID: "job-auto", Completed: true, Cancelled: true, CreatedAt: now.Unix(), Airing: channels.Airing{Title: "SVU", SeasonNumber: 13, EpisodeNumber: 23, Categories: []string{"Episode"}}},
		{ID: "f-cancel-manual", JobID: "job-manual", Completed: true, Cancelled: true, CreatedAt: now.Unix(), Airing: channels.Airing{Title: "Manual Show", SeasonNumber: 1, EpisodeNumber: 1, Categories: []string{"Episode"}}},
		{ID: "f-cancel-fav", JobID: "job-fav", Completed: true, Cancelled: true, Favorited: true, CreatedAt: now.Unix(), Airing: channels.Airing{Title: "Fav Show", SeasonNumber: 1, EpisodeNumber: 2, Categories: []string{"Episode"}}},
	}

	var deleted []string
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
			_ = json.NewEncoder(w).Encode(dvrFiles)
		case r.Method == http.MethodDelete:
			deleted = append(deleted, r.URL.Path)
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/library/watched-by-anyone" {
			_ = json.NewEncoder(w).Encode(holyarrs.AnyoneWatched{})
			return
		}
		t.Fatalf("cancelled recordings should never trigger library API calls: %s", r.URL.Path)
	}))
	defer haSrv.Close()

	dvr := channels.NewClient(dvrSrv.URL)
	cache := channels.NewCache(dvr)
	cache.Refresh(context.Background())

	cfg := config.Config{
		HolyArrsTarget:    haSrv.URL,
		HolyArrsToken:     "tok",
		ChannelsURL:       dvrSrv.URL,
		AutoImportEnabled: true,
		AutoCleanupMode:   config.AutoCleanupOff,
	}
	m := NewManager(cfg, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	m.SetNow(func() time.Time { return now })
	m.SetAutoJobCheck(func(jobID string) bool { return jobID != "job-manual" })
	m.Sync(context.Background())
	if len(deleted) != 0 {
		t.Fatalf("expected 0 deletions when AutoCleanupMode=off, got %v", deleted)
	}
	for _, rv := range m.List() {
		if rv.Status != StatusCorrupted || rv.Error != cancelledErrorMsg {
			t.Fatalf("file %s got status=%q err=%q, want %q / %q", rv.FileID, rv.Status, rv.Error, StatusCorrupted, cancelledErrorMsg)
		}
	}
	if _, err := m.ManualTrigger(context.Background(), "f-cancel-auto", 0, 0, 0, false); err == nil {
		t.Fatalf("expected ManualTrigger to reject cancelled recording")
	} else if cfg.DVRFolder == "" {
		cfgWithDir := cfg
		cfgWithDir.DVRFolder = t.TempDir()
		mDir := NewManager(cfgWithDir, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
		if _, err := mDir.ManualTrigger(context.Background(), "f-cancel-auto", 0, 0, 0, false); err == nil || !strings.Contains(err.Error(), "cancelled") {
			t.Fatalf("expected ManualTrigger cancelled error, got %v", err)
		}
	}

	cfgOn := cfg
	cfgOn.AutoCleanupMode = config.AutoCleanupImported
	cfgOn.AutoCleanupAfterDays = 7
	mOn := NewManager(cfgOn, dvr, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
	mOn.SetNow(func() time.Time { return now })
	mOn.SetAutoJobCheck(func(jobID string) bool { return jobID != "job-manual" })
	mOn.Sync(context.Background())
	if len(deleted) != 1 || deleted[0] != "/dvr/files/f-cancel-auto" {
		t.Fatalf("expected only /dvr/files/f-cancel-auto trashed, got %v", deleted)
	}
}

func TestShouldSkipCheckedRetriesFailedAfter15Min(t *testing.T) {
	now := time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC)
	rec := Record{Status: StatusFailed, Fingerprint: "fp", CheckedAt: now.Add(-10 * time.Minute)}
	if !shouldSkipChecked(rec, true, "fp", now, true) {
		t.Fatal("expected StatusFailed to be skipped within 15 minutes")
	}
	rec.CheckedAt = now.Add(-16 * time.Minute)
	if shouldSkipChecked(rec, true, "fp", now, true) {
		t.Fatal("expected StatusFailed to be retried after 15 minutes")
	}
}
