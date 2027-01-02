package dvrsource

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/match"
)

func TestReleasesCapsSearchAndGrab(t *testing.T) {
	now := time.Unix(1700000000, 0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dvr/guide/search/groups":
			_ = json.NewEncoder(w).Encode([]channels.GuideGroup{
				{ID: "MV1", Name: "Star Wars: A New Hope (1977)", SeriesID: "MV1", Categories: []string{"Movie"}},
			})
		case "/dvr/guide/airings/MV1":
			_ = json.NewEncoder(w).Encode(map[string]any{"airings": []channels.Airing{
				{
					Source:      "tms",
					Channel:     "6086",
					Time:        now.Unix() + 3600,
					Duration:    7200,
					Title:       "Star Wars: A New Hope (1977)",
					ReleaseYear: 1977,
					Categories:  []string{"Movie", "Feature Film"},
					Tags:        []string{"HD 1080i", "HDTV"},
					ProgramID:   "MV1",
				},
				{
					Source:     "tms",
					Channel:    "6086",
					Time:       now.Unix() + 999999, // outside 72h window
					Duration:   7200,
					Title:      "Star Wars: A New Hope (1977)",
					Categories: []string{"Movie"},
					ProgramID:  "MV1-far",
				},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := config.Config{ChannelsURL: srv.URL, DVRWindowHours: 72}
	cache := channels.NewCache(channels.NewClient(srv.URL))
	h := NewHandler(cfg, channels.NewClient(srv.URL), cache, match.NewSourceFilter([]string{"tunarr", "virtual"}))
	h.SetNow(func() time.Time { return now })

	caps := h.HandleReleaseFetch(context.Background(), FeedCall{Method: "GET", Path: "/api", Query: "t=caps"})
	if caps.Status != 200 || !strings.Contains(string(caps.Body), "movie-search") {
		t.Fatalf("unexpected caps: %d %s", caps.Status, string(caps.Body))
	}

	res := h.HandleReleaseFetch(context.Background(), FeedCall{Method: "GET", Path: "/api", Query: "t=movie&q=Star+Wars"})
	if res.Status != 200 {
		t.Fatalf("search status %d: %s", res.Status, string(res.Body))
	}
	var parsed rssXML
	if err := xml.Unmarshal(res.Body, &parsed); err != nil {
		t.Fatalf("invalid rss xml: %v", err)
	}
	if len(parsed.Channel.Items) != 1 {
		t.Fatalf("expected 1 in-window item, got %d", len(parsed.Channel.Items))
	}
	item := parsed.Channel.Items[0]
	if !strings.Contains(item.Title, "1080p.HDTV.x264-ChannelsDVR") {
		t.Fatalf("unexpected title: %q", item.Title)
	}
	ref := strings.TrimPrefix(item.GUID, "channels-dvr:")
	grab := h.HandleReleaseFetch(context.Background(), FeedCall{Method: "GET", Path: "/grab", Query: "ref=" + ref})
	if grab.Status != 200 || !strings.Contains(string(grab.Body), `"ProgramID":"MV1"`) {
		t.Fatalf("unexpected grab: %d %s", grab.Status, string(grab.Body))
	}
}

func TestDownloaderLifecycleQueuedToFinished(t *testing.T) {
	now := time.Unix(1700000000, 0)
	dvrRoot := t.TempDir()
	recRel := "Movies/Star Wars (1977).mpg"
	full := filepath.Join(dvrRoot, filepath.FromSlash(recRel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte("mpegdata"), 0o644); err != nil {
		t.Fatal(err)
	}

	var files []channels.DVRFile
	var activity map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/jobs/new":
			_ = json.NewEncoder(w).Encode(channels.Job{ID: "job1"})
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Booted: true})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running", Activity: activity})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(channels.Lineups{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/jobs":
			_ = json.NewEncoder(w).Encode([]channels.Job{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]channels.Rule{})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/files":
			_ = json.NewEncoder(w).Encode(files)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := config.Config{ChannelsURL: srv.URL, DVRFolder: dvrRoot, WaitForComskip: true, ComskipTimeoutMin: 30}
	dvr := channels.NewClient(srv.URL)
	cache := channels.NewCache(dvr)
	h := NewHandler(cfg, dvr, cache, match.NewSourceFilter(nil))
	h.SetNow(func() time.Time { return now })

	desc, _ := json.Marshal(GrabDescriptor{
		Ref: "ref1",
		Airing: channels.Airing{
			Source:   "tms",
			Channel:  "6086",
			Time:     now.Unix() + 3600,
			Duration: 7200,
			Title:    "Star Wars",
		},
	})
	addRaw, _ := json.Marshal(AddJob{Name: "Star.Wars.1977.1080p.HDTV.x264-ChannelsDVR", Category: "holyarrs", File: desc})
	out, errMsg := h.HandleDownloaderOp(context.Background(), "add", addRaw)
	if errMsg != "" {
		t.Fatalf("add error: %s", errMsg)
	}
	id := out.(map[string]string)["id"]

	// Before airing -> queued (never stalled).
	getRaw, _ := json.Marshal(map[string]string{"id": id})
	j, errMsg := h.HandleDownloaderOp(context.Background(), "get", getRaw)
	if errMsg != "" || j.(DownloadJob).State != "queued" {
		t.Fatalf("expected queued, got %+v err=%s", j, errMsg)
	}

	// Processed=true alone (without CommercialDetectSource/Commercials) stays waiting.
	files = []channels.DVRFile{{ID: "f1", JobID: "job1", Path: recRel, Completed: true, Processed: true, UpdatedAt: now.UnixMilli()}}
	cache.Refresh(context.Background())
	j, errMsg = h.HandleDownloaderOp(context.Background(), "get", getRaw)
	if errMsg != "" || j.(DownloadJob).State != "downloading" || j.(DownloadJob).Detail != "comskip processing" {
		t.Fatalf("expected downloading/comskip processing, got %+v err=%s", j, errMsg)
	}

	// Active avprocessor/comskip job blocks finishing even after CommercialDetectSource appears.
	files[0].CommercialDetectSource = "enhancedv2"
	activity = map[string]string{"4-avprocessor-0-filef1": "Video processing"}
	cache.Refresh(context.Background())
	j, errMsg = h.HandleDownloaderOp(context.Background(), "get", getRaw)
	if errMsg != "" || j.(DownloadJob).State != "downloading" {
		t.Fatalf("expected downloading while activity active, got %+v err=%s", j, errMsg)
	}

	// Recording done + Comskip done -> finished with ContentPath.
	activity = nil
	cache.Refresh(context.Background())
	j, errMsg = h.HandleDownloaderOp(context.Background(), "get", getRaw)
	dj := j.(DownloadJob)
	if errMsg != "" || dj.State != "finished" || dj.ContentPath == "" || dj.Size != 8 {
		t.Fatalf("expected finished, got %+v err=%s", dj, errMsg)
	}

	// Millisecond UpdatedAt timeout releases stuck file when Comskip never ran.
	files = []channels.DVRFile{{ID: "f1", JobID: "job1", Path: recRel, Completed: true, Processed: true, UpdatedAt: now.Add(-35 * time.Minute).UnixMilli()}}
	cache.Refresh(context.Background())
	j, errMsg = h.HandleDownloaderOp(context.Background(), "get", getRaw)
	if errMsg != "" || j.(DownloadJob).State != "finished" {
		t.Fatalf("expected ms UpdatedAt timeout to finish, got %+v err=%s", j, errMsg)
	}

	// Cancelled mid-recording reports failed even when Completed is also true.
	files = []channels.DVRFile{{ID: "f1", JobID: "job1", Path: recRel, Completed: true, Cancelled: true, Processed: true, UpdatedAt: now.UnixMilli()}}
	cache.Refresh(context.Background())
	j, errMsg = h.HandleDownloaderOp(context.Background(), "get", getRaw)
	if errMsg != "" || j.(DownloadJob).State != "failed" {
		t.Fatalf("expected cancelled recording to fail, got %+v err=%s", j, errMsg)
	}

	// Removing after recording refuses file deletion.
	remRaw, _ := json.Marshal(map[string]any{"id": id, "delete_files": true})
	now = now.Add(3 * time.Hour)
	_, errMsg = h.HandleDownloaderOp(context.Background(), "remove", remRaw)
	if !IsUnsupportedErr(errMsg) {
		t.Fatalf("expected unsupported remove error, got %q", errMsg)
	}
}
