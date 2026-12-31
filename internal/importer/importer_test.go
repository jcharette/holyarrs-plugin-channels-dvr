package importer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	cache := channels.NewCache(channels.NewClient(dvrSrv.URL))
	cache.Refresh(context.Background())

	m := NewManager(cfg, cache, holyarrs.NewClient(haSrv.URL, "tok"), nil)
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
