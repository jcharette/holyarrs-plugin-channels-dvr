package channels

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientReadAndWrite(t *testing.T) {
	var gotJob NewJobRequest
	var gotRule NewRuleRequest
	var deletedPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			_ = json.NewEncoder(w).Encode(Status{Name: "channels-dvr", Version: "2026.12.20", Booted: true})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr":
			_ = json.NewEncoder(w).Encode(DVRInfo{Enabled: true, Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(Lineups{"10C06D6C": "USA-OTA", "M3U-Tunarr": "XMLTV-Tunarr"})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/jobs":
			_ = json.NewEncoder(w).Encode([]Job{{ID: "j1", Name: "Celtics", Time: 1798736400, Duration: 7200}})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]Rule{{ID: "r1", Name: "Boston Celtics", NumJobs: 1}})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/guide/search/airings":
			_ = json.NewEncoder(w).Encode([]Airing{{
				Source:      "tms",
				Channel:     "6086",
				Title:       "Arrival (2016)",
				ReleaseYear: 2016,
				Time:        1799103600,
				Duration:    7200,
				ProgramID:   "MV123",
			}})
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/jobs/new":
			if err := json.NewDecoder(r.Body).Decode(&gotJob); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(Job{ID: "created-j1", Name: gotJob.Name})
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/rules/new":
			if err := json.NewDecoder(r.Body).Decode(&gotRule); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(Rule{ID: "created-r1", Name: gotRule.Name})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/dvr/"):
			deletedPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL)
	ctx := context.Background()

	cache := NewCache(c)
	snap := cache.Refresh(ctx)
	if !snap.Connected || len(snap.Jobs) != 1 || len(snap.Rules) != 1 {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}

	airings, err := cache.SearchAirings(ctx, "Arrival")
	if err != nil || len(airings) != 1 {
		t.Fatalf("SearchAirings: %v len=%d", err, len(airings))
	}
	ref := AiringRef(airings[0])
	if got, ok := cache.LookupAiring(ref); !ok || got.ProgramID != "MV123" {
		t.Fatalf("LookupAiring(%s) failed", ref)
	}

	job, err := c.ScheduleJob(ctx, NewJobRequest{
		Name:         "Arrival (2016)",
		Time:         1799103600,
		Duration:     7200,
		Channels:     []string{"6086"},
		PaddingStart: 60,
		PaddingEnd:   180,
		Airing:       airings[0],
	})
	if err != nil || job.ID != "created-j1" || gotJob.PaddingEnd != 180 {
		t.Fatalf("ScheduleJob: job=%+v err=%v", job, err)
	}

	rule, err := c.CreateRule(ctx, NewRuleRequest{
		Name:         "Severance",
		EQ:           map[string]string{"SeriesID": "999"},
		IN:           map[string][]string{"Tags": {"New"}},
		PaddingStart: 60,
		PaddingEnd:   180,
	})
	if err != nil || rule.ID != "created-r1" || gotRule.EQ["SeriesID"] != "999" {
		t.Fatalf("CreateRule: rule=%+v err=%v", rule, err)
	}

	if err := c.DeleteJob(ctx, "j1"); err != nil || deletedPath != "/dvr/jobs/j1" {
		t.Fatalf("DeleteJob: path=%q err=%v", deletedPath, err)
	}
	if err := c.DeleteRule(ctx, "r1"); err != nil || deletedPath != "/dvr/rules/r1" {
		t.Fatalf("DeleteRule: path=%q err=%v", deletedPath, err)
	}
	if err := c.DeleteJob(ctx, "../bad"); err == nil {
		t.Fatal("expected error for path traversal job id")
	}
}

func TestClientFileWatchAndDelete(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient(srv.URL)
	ctx := context.Background()

	if err := c.MarkFileWatched(ctx, "42"); err != nil {
		t.Fatalf("MarkFileWatched error: %v", err)
	}
	if err := c.MarkFileUnwatched(ctx, "42"); err != nil {
		t.Fatalf("MarkFileUnwatched error: %v", err)
	}
	if err := c.DeleteFile(ctx, "42"); err != nil {
		t.Fatalf("DeleteFile error: %v", err)
	}
	want := []string{"PUT /dvr/files/42/watch", "DELETE /dvr/files/42/watch", "DELETE /dvr/files/42"}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	if err := c.DeleteFile(ctx, "../evil"); err == nil {
		t.Fatal("expected error for invalid file id")
	}
	if err := c.MarkFileWatched(ctx, "a/b"); err == nil {
		t.Fatal("expected error for invalid file id")
	}
	if err := c.RedetectCommercials(ctx, "42"); err != nil {
		t.Fatalf("RedetectCommercials error: %v", err)
	}
	if calls[len(calls)-1] != "POST /dvr/files/42/comskip" {
		t.Fatalf("last call = %q, want POST /dvr/files/42/comskip", calls[len(calls)-1])
	}
	if err := c.RedetectCommercials(ctx, "../evil"); err == nil {
		t.Fatal("expected error for invalid file id")
	}
}

func TestSearchTitleAiringsUsesGroupsAndCachesRefs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dvr/guide/search/groups":
			_ = json.NewEncoder(w).Encode([]GuideGroup{
				{ID: "MV009362150000", Name: "Star Wars: A New Hope (1977)", SeriesID: "MV009362150000", Categories: []string{"Movie", "Feature Film"}},
				{ID: "MV007846800000", Name: "Star Wars: The Empire Strikes Back (1980)", SeriesID: "MV007846800000", Categories: []string{"Movie", "Feature Film"}},
			})
		case "/dvr/guide/airings/MV009362150000":
			_ = json.NewEncoder(w).Encode(showAiringsResponse{Airings: []Airing{
				{Source: "tms", Channel: "6086", Time: 1799103600, Duration: 10800, Title: "Star Wars: A New Hope (1977)", ProgramID: "MV009362150000"},
			}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cache := NewCache(NewClient(srv.URL))
	got, err := cache.SearchTitleAirings(context.Background(), "Star Wars", "movie", 1977)
	if err != nil || len(got) != 1 {
		t.Fatalf("got len=%d err=%v", len(got), err)
	}
	if _, ok := cache.LookupAiring(AiringRef(got[0])); !ok {
		t.Fatal("expected group-fetched airing ref to be cached")
	}
}

func TestDevicesAndStreamDeviceGuide(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/devices":
			_ = json.NewEncoder(w).Encode([]Device{
				{DeviceID: "M3U-FastChannels Pluto TV US", FriendlyName: "Pluto"},
			})
		case "/devices/M3U-FastChannels Pluto TV US/guide":
			gotPath = r.URL.EscapedPath() + "?" + r.URL.RawQuery
			_ = json.NewEncoder(w).Encode([]GuideChannelEntry{
				{
					Channel: struct {
						Number  string   `json:"Number"`
						Name    string   `json:"Name"`
						Station string   `json:"Station"`
						Hidden  FlexBool `json:"Hidden,omitempty"`
					}{Number: "2001", Name: "Movies"},
					Airings: []Airing{
						{Title: "First Movie", Time: 1700000000, Duration: 7200},
						{Title: "Second Movie", Time: 1700007200, Duration: 7200},
					},
				},
				{
					Channel: struct {
						Number  string   `json:"Number"`
						Name    string   `json:"Name"`
						Station string   `json:"Station"`
						Hidden  FlexBool `json:"Hidden,omitempty"`
					}{Number: "6112", Name: "Hidden", Hidden: true},
					Airings: []Airing{
						{Title: "Should Be Skipped", Time: 1700000000, Duration: 3600},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL)
	devs, err := c.Devices(context.Background())
	if err != nil || len(devs) != 1 || devs[0].DeviceID != "M3U-FastChannels Pluto TV US" {
		t.Fatalf("Devices() = %+v, err=%v", devs, err)
	}

	var got []Airing
	err = c.StreamDeviceGuide(context.Background(), devs[0].DeviceID, 86400, func(a Airing) bool {
		got = append(got, a)
		return len(got) < 1 // stop early after first airing
	})
	if err != nil {
		t.Fatalf("StreamDeviceGuide() err=%v", err)
	}
	if !strings.Contains(gotPath, "M3U-FastChannels%20Pluto%20TV%20US/guide?duration=86400") {
		t.Fatalf("unexpected escaped guide path: %q", gotPath)
	}
	if len(got) != 1 || got[0].Channel != "2001" || got[0].Title != "First Movie" {
		t.Fatalf("unexpected streamed airings: %+v", got)
	}
	if err := c.StreamDeviceGuide(context.Background(), "../bad", 3600, func(Airing) bool { return true }); err == nil {
		t.Fatal("expected traversal rejection")
	}
}
