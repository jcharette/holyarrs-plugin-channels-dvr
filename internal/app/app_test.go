package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
)

func assertValidCard(t *testing.T, c holyarrs.Card) {
	t.Helper()
	if strings.TrimSpace(c.Title) == "" || strings.ContainsAny(c.Title, "<>") {
		t.Fatalf("invalid card title: %q", c.Title)
	}
	if len(c.Rows) > 20 {
		t.Fatalf("too many card rows: %d", len(c.Rows))
	}
	for i, r := range c.Rows {
		if strings.TrimSpace(r.Text) == "" || utf8.RuneCountInString(r.Text) > 200 || strings.ContainsAny(r.Text, "<>") {
			t.Fatalf("row %d invalid text: %q", i, r.Text)
		}
		if utf8.RuneCountInString(r.Sub) > 200 || strings.ContainsAny(r.Sub, "<>") {
			t.Fatalf("row %d invalid sub: %q", i, r.Sub)
		}
		if utf8.RuneCountInString(r.Value) > 12 || strings.ContainsAny(r.Value, "<>\n\r\t") {
			t.Fatalf("row %d invalid value: %q", i, r.Value)
		}
	}
}

func TestAppHooksPermissionsAndActions(t *testing.T) {
	now := time.Now().Truncate(time.Second)

	var (
		mu          sync.Mutex
		jobsCreated int
		rulesMade   int
		jobsDeleted int
		widgetCard  holyarrs.Card
	)

	dvrSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/status":
			_ = json.NewEncoder(w).Encode(channels.Status{Name: "channels-dvr", Version: "2026.12.20", Booted: true})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr":
			_ = json.NewEncoder(w).Encode(channels.DVRInfo{Enabled: true, Status: "running"})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/lineups":
			_ = json.NewEncoder(w).Encode(channels.Lineups{"10C06D6C": "USA-OTA", "M3U-Tunarr": "XMLTV-Tunarr"})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/jobs":
			_ = json.NewEncoder(w).Encode([]channels.Job{{
				ID:       "j-sport",
				Name:     "College Football",
				Time:     now.Unix() + 3600,
				Duration: 7200,
				Channels: []string{"5015"},
				Airing: channels.Airing{
					Source:     "tms",
					Channel:    "5015",
					Time:       now.Unix() + 3600,
					Duration:   7200,
					Title:      "College Football",
					EventTitle: "Bowl <Game>",
					Categories: []string{"Sports", "Sports event"},
				},
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/rules":
			_ = json.NewEncoder(w).Encode([]channels.Rule{{ID: "r1", Name: "Boston Celtics", NumJobs: 1}})
		case r.Method == http.MethodGet && r.URL.Path == "/dvr/guide/search/airings":
			_ = json.NewEncoder(w).Encode([]channels.Airing{
				{
					Source:      "tms",
					Channel:     "6086",
					Time:        now.Unix() + 7200,
					Duration:    7200,
					Title:       "Arrival (2016)",
					Categories:  []string{"Movie", "Feature Film"},
					SeriesID:    "MV123",
					ProgramID:   "MV123",
					ReleaseYear: 2016,
				},
				{
					Source:      "xmltv:Tunarr",
					Channel:     "9001",
					Time:        now.Unix() + 8000,
					Duration:    7200,
					Title:       "Arrival (2016)",
					Categories:  []string{"Movie"},
					SeriesID:    "tunarr-1",
					ProgramID:   "tunarr-1",
					ReleaseYear: 2016,
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/jobs/new":
			mu.Lock()
			jobsCreated++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(channels.Job{ID: "j-new", Name: "Arrival"})
		case r.Method == http.MethodPost && r.URL.Path == "/dvr/rules/new":
			mu.Lock()
			rulesMade++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(channels.Rule{ID: "r-new", Name: "Severance"})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/dvr/jobs/"):
			mu.Lock()
			jobsDeleted++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	haSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugin-hooks/home-widget":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&widgetCard)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/42":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   42,
				"kind": "movie",
				"name": "Arrival",
				"year": 2016,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/titles/99":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":   99,
				"kind": "movie",
				"name": "Nonexistent Movie",
				"year": 2099,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer haSrv.Close()

	cfg := config.Config{
		HolyArrsTarget:  haSrv.URL,
		HolyArrsToken:   "hap_test",
		ChannelsURL:     dvrSrv.URL,
		ExcludeSources:  []string{"M3U-Tunarr", "VIRTUAL", "tunarr", "virtual"},
		PaddingStartSec: 60,
		PaddingEndSec:   180,
	}
	a := New(cfg, nil)
	a.now = func() time.Time { return now }

	ctx := context.Background()
	snap := a.cache.Refresh(ctx)
	a.updateHomeWidget(ctx, snap)

	mu.Lock()
	wc := widgetCard
	mu.Unlock()
	assertValidCard(t, wc)
	if len(wc.Rows) < 2 || wc.Rows[0].Value != "1" {
		t.Fatalf("unexpected home widget card: %+v", wc)
	}

	// Title-section card: matches movie 42 (excludes Tunarr), nil for movie 99.
	res42, err := a.matchLibraryTitle(ctx, 42, "movie")
	if err != nil {
		t.Fatalf("matchLibraryTitle(42): %v", err)
	}
	card42 := BuildTitleCard(now, res42)
	if card42 == nil || len(card42.Rows) != 1 || card42.Rows[0].Value != "" || !strings.HasPrefix(card42.Rows[0].Sub, "AIRING · ") {
		t.Fatalf("unexpected card42: %+v", card42)
	}
	assertValidCard(t, *card42)

	res99, err := a.matchLibraryTitle(ctx, 99, "movie")
	if err != nil {
		t.Fatalf("matchLibraryTitle(99): %v", err)
	}
	if card99 := BuildTitleCard(now, res99); card99 != nil {
		t.Fatalf("expected nil card for unmatched movie, got %+v", card99)
	}

	// Static HTML injects boot nonce and owner flag derived only from viewer.
	owner := &holyarrs.Viewer{ID: 1, Owner: true}
	member := &holyarrs.Viewer{ID: 2, Owner: false}

	htmlAns := a.serveStatic("dvr.html", owner)
	if htmlAns.Status != 200 || !strings.Contains(string(htmlAns.Body), `cdvr-boot`) {
		t.Fatalf("expected boot meta in dvr.html, status=%d", htmlAns.Status)
	}
	ownerNonce := a.nonces.issue(owner.ID)
	memberNonce := a.nonces.issue(member.ID)

	// Invalid JSONP callback must be refused.
	if ans, ok := a.handleRPC(ctx, "rpc/dashboard/bad-cb!.js", owner); !ok || ans.Status != 400 {
		t.Fatalf("expected 400 for invalid callback, got ok=%v status=%d", ok, ans.Status)
	}

	ref := res42.Airings[0].Ref
	recPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"ref":"` + ref + `"}`))

	// Non-owner rejected without calling Channels DVR.
	ans, _ := a.handleRPC(ctx, "rpc/act/"+memberNonce+"/record_airing/"+recPayload+"/cb1.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection, got %s", string(ans.Body))
	}
	// Wrong viewer nonce rejected.
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/record_airing/"+recPayload+"/cb2.js", owner)
	if !strings.Contains(string(ans.Body), "expired or invalid") {
		t.Fatalf("expected nonce rejection, got %s", string(ans.Body))
	}

	mu.Lock()
	if jobsCreated != 0 {
		t.Fatalf("unauthorized calls created %d jobs", jobsCreated)
	}
	mu.Unlock()

	// Valid owner + nonce schedules airing, creates pass, deletes job.
	ans, _ = a.handleRPC(ctx, "rpc/act/"+ownerNonce+"/record_airing/"+recPayload+"/cb3.js", owner)
	if !strings.Contains(string(ans.Body), `"ok":true`) {
		t.Fatalf("expected ok for owner record_airing, got %s", string(ans.Body))
	}

	passPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"series_id":"999","name":"Severance","all_eps":false}`))
	ans, _ = a.handleRPC(ctx, "rpc/act/"+ownerNonce+"/create_pass/"+passPayload+"/cb4.js", owner)
	if !strings.Contains(string(ans.Body), `"ok":true`) {
		t.Fatalf("expected ok for owner create_pass, got %s", string(ans.Body))
	}

	delPayload := base64.RawURLEncoding.EncodeToString([]byte(`{"id":"j-sport"}`))
	ans, _ = a.handleRPC(ctx, "rpc/act/"+ownerNonce+"/delete_job/"+delPayload+"/cb5.js", owner)
	if !strings.Contains(string(ans.Body), `"ok":true`) {
		t.Fatalf("expected ok for owner delete_job, got %s", string(ans.Body))
	}

	mu.Lock()
	defer mu.Unlock()
	if jobsCreated != 1 || rulesMade != 1 || jobsDeleted != 1 {
		t.Fatalf("unexpected write counts: jobs=%d rules=%d deletes=%d", jobsCreated, rulesMade, jobsDeleted)
	}
}

func TestRPCSearchFiltersPlaceholdersAndRanksTitleMatches(t *testing.T) {
	now := time.Now().Truncate(time.Second)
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
		case "/dvr/guide/search/airings":
			_ = json.NewEncoder(w).Encode([]channels.Airing{
				{Source: "xmltv:FastChannels", Channel: "5934", Time: now.Unix() + 3600, Duration: 3600, Title: "Event Ended", SearchScore: 0.9},
				{Source: "xmltv:FastChannels", Channel: "5933", Time: now.Unix() + 3600, Duration: 3600, Title: "Event Not Started", SearchScore: 0.8},
				{Source: "tms", Channel: "5001", Time: now.Unix() + 7200, Duration: 3600, Title: "Sports Desk", Summary: "Mentions Bruins briefly", SearchScore: 0.5},
				{Source: "tms", Channel: "5381", Time: now.Unix() + 9000, Duration: 3600, Title: "NHL Hockey", EventTitle: "Boston Bruins at Flyers", SearchScore: 0.1},
				{Source: "tms", Channel: "5381", Time: now.Unix() + 5000, Duration: 1800, Title: "Bruins Postgame Final", SearchScore: 0.3},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer dvrSrv.Close()

	a := New(config.Config{ChannelsURL: dvrSrv.URL, ExcludeSources: []string{"M3U-Tunarr", "VIRTUAL"}}, nil)
	a.now = func() time.Time { return now }
	q := base64.RawURLEncoding.EncodeToString([]byte(`{"q":"bruins"}`))
	res := a.rpcSearch(context.Background(), q)
	if !res.OK || len(res.Airings) != 3 {
		t.Fatalf("got ok=%v len=%d: %+v", res.OK, len(res.Airings), res.Airings)
	}
	if res.Airings[0].Title != "Bruins Postgame Final" {
		t.Fatalf("first result = %q, want Bruins Postgame Final", res.Airings[0].Title)
	}
	if res.Airings[1].EventTitle != "Boston Bruins at Flyers" {
		t.Fatalf("second result event_title = %q, want Boston Bruins at Flyers", res.Airings[1].EventTitle)
	}
	if res.Airings[2].Title != "Sports Desk" {
		t.Fatalf("third result = %q, want Sports Desk", res.Airings[2].Title)
	}
}

func TestRPCOpportunitiesPermissionsAndDismiss(t *testing.T) {
	a := New(config.Config{
		ChannelsURL:     "http://127.0.0.1:8089",
		ExcludeSources:  []string{"M3U-Tunarr"},
		ScanWindowHours: 48,
		AutoRecordMode:  config.AutoRecordOff,
	}, nil)
	ctx := context.Background()
	owner := &holyarrs.Viewer{ID: 1, Owner: true}
	member := &holyarrs.Viewer{ID: 2, Owner: false}
	ownerNonce := a.nonces.issue(owner.ID)
	memberNonce := a.nonces.issue(member.ID)

	// Non-owner and nil viewer rejected on ALL read RPCs.
	for _, path := range []string{
		"rpc/dashboard/cb1.js",
		"rpc/recordings/cb1.js",
		"rpc/opportunities/cb1.js",
		"rpc/requests/cb1.js",
		"rpc/libsearch/e30/cb1.js",
		"rpc/search/e30/cb1.js",
		"rpc/title/1/movie/cb1.js",
	} {
		ans, ok := a.handleRPC(ctx, path, member)
		if !ok || ans.Status != 200 || !strings.Contains(string(ans.Body), "owner permission required") {
			t.Fatalf("expected owner rejection for member on %s, got ok=%v status=%d body=%s", path, ok, ans.Status, string(ans.Body))
		}
		ans, ok = a.handleRPC(ctx, path, nil)
		if !ok || ans.Status != 200 || !strings.Contains(string(ans.Body), "owner permission required") {
			t.Fatalf("expected owner rejection for nil viewer on %s, got ok=%v status=%d body=%s", path, ok, ans.Status, string(ans.Body))
		}
	}

	ans, ok := a.handleRPC(ctx, "rpc/opportunities/cb1.js", owner)
	if !ok || ans.Status != 200 || !strings.Contains(string(ans.Body), `"window_hours":48`) {
		t.Fatalf("unexpected opportunities response: ok=%v status=%d body=%s", ok, ans.Status, string(ans.Body))
	}

	// Non-owner cannot trigger scan or dismiss.
	p := base64.RawURLEncoding.EncodeToString([]byte(`{"key":"movie:1"}`))
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/dismiss_opportunity/"+p+"/cb2.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection, got %s", string(ans.Body))
	}

	// Owner can dismiss an opportunity key.
	ans, _ = a.handleRPC(ctx, "rpc/act/"+ownerNonce+"/dismiss_opportunity/"+p+"/cb3.js", owner)
	if !strings.Contains(string(ans.Body), `"ok":true`) {
		t.Fatalf("expected ok for dismiss_opportunity, got %s", string(ans.Body))
	}

	// Non-owner cannot dismiss a show group; owner can.
	gp := base64.RawURLEncoding.EncodeToString([]byte(`{"title_id":10,"kind":"missing","is_fast":false}`))
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/dismiss_group/"+gp+"/cb4.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection for dismiss_group, got %s", string(ans.Body))
	}
	ans, _ = a.handleRPC(ctx, "rpc/act/"+ownerNonce+"/dismiss_group/"+gp+"/cb5.js", owner)
	if !strings.Contains(string(ans.Body), `"ok":true`) {
		t.Fatalf("expected ok for dismiss_group, got %s", string(ans.Body))
	}
}

func TestRPCRequestsAndHomeWidget(t *testing.T) {
	now := time.Now()
	a := New(config.Config{
		ChannelsURL:             "http://127.0.0.1:8089",
		ExcludeSources:          []string{"M3U-Tunarr"},
		AutoRecordRequests:      config.AutoRecordReqOff,
		RequestFallbackDelayMin: 30,
	}, nil)
	ctx := context.Background()
	owner := &holyarrs.Viewer{ID: 1, Owner: true}
	member := &holyarrs.Viewer{ID: 2, Owner: false}
	ownerNonce := a.nonces.issue(owner.ID)
	memberNonce := a.nonces.issue(member.ID)

	ans, ok := a.handleRPC(ctx, "rpc/requests/cb1.js", owner)
	if !ok || ans.Status != 200 || !strings.Contains(string(ans.Body), `"auto_mode":"off"`) {
		t.Fatalf("unexpected requests response: ok=%v status=%d body=%s", ok, ans.Status, string(ans.Body))
	}

	p := base64.RawURLEncoding.EncodeToString([]byte(`{"ask_id":99}`))
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/dismiss_request/"+p+"/cb2.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection for dismiss_request, got %s", string(ans.Body))
	}
	ans, _ = a.handleRPC(ctx, "rpc/act/"+ownerNonce+"/dismiss_request/"+p+"/cb3.js", owner)
	if !strings.Contains(string(ans.Body), `"ok":true`) {
		t.Fatalf("expected ok for dismiss_request, got %s", string(ans.Body))
	}

	// Event triggers debounced sync channel without blocking.
	a.handleHolyArrsEvent(holyarrs.EventLine{Event: "request.approved", ID: 1})
	select {
	case <-a.reqCh:
	default:
		t.Fatal("expected request.approved event to enqueue reqCh")
	}

	card := BuildHomeWidget(now, channels.Snapshot{Connected: true}, 2)
	assertValidCard(t, card)
	if len(card.Rows) < 2 || card.Rows[1].Value != "2" || card.Rows[1].Text != "Requests airing soon" {
		t.Fatalf("expected Requests airing soon widget row, got %+v", card.Rows)
	}
	if strings.ContainsAny(card.Rows[1].Link, "?#") {
		t.Fatalf("widget link must not contain query or hash: %q", card.Rows[1].Link)
	}
}

func TestRPCRecordingsCleanupAndPermissions(t *testing.T) {
	a := New(config.Config{
		ChannelsURL:          "http://127.0.0.1:8089",
		ExcludeSources:       []string{"M3U-Tunarr"},
		AutoCleanupMode:      config.AutoCleanupOff,
		AutoCleanupAfterDays: 7,
		SyncWatchedToDVR:     false,
	}, nil)
	ctx := context.Background()
	owner := &holyarrs.Viewer{ID: 1, Owner: true}
	member := &holyarrs.Viewer{ID: 2, Owner: false}
	memberNonce := a.nonces.issue(member.ID)

	ans, ok := a.handleRPC(ctx, "rpc/recordings/cb1.js", owner)
	if !ok || ans.Status != 200 || !strings.Contains(string(ans.Body), `"auto_cleanup_mode":"off"`) || !strings.Contains(string(ans.Body), `"auto_cleanup_after_days":7`) {
		t.Fatalf("unexpected recordings response: ok=%v status=%d body=%s", ok, ans.Status, string(ans.Body))
	}

	p := base64.RawURLEncoding.EncodeToString([]byte(`{"file_id":"f1"}`))
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/delete_recording/"+p+"/cb2.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection for delete_recording, got %s", string(ans.Body))
	}
	wp := base64.RawURLEncoding.EncodeToString([]byte(`{"file_id":"f1","watched":true}`))
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/mark_watched_dvr/"+wp+"/cb3.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection for mark_watched_dvr, got %s", string(ans.Body))
	}
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/redetect_comskip/"+p+"/cb4.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection for redetect_comskip, got %s", string(ans.Body))
	}
	ans, _ = a.handleRPC(ctx, "rpc/act/"+memberNonce+"/send_import_webhook/"+p+"/cb5.js", member)
	if !strings.Contains(string(ans.Body), "owner permission required") {
		t.Fatalf("expected owner rejection for send_import_webhook, got %s", string(ans.Body))
	}
}
