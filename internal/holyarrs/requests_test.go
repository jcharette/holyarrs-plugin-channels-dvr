package holyarrs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestListAsks(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/asks" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"asks": []map[string]any{
				{
					"id":          42,
					"kind":        "movie",
					"name":        "Dune",
					"year":        2021,
					"state":       "approved",
					"state_label": "Approved",
					"title_id":    7,
					"asked_by":    map[string]any{"id": 1, "name": "owner"},
					"step":        map[string]any{"kind": "downloading", "text": "active"},
				},
				{
					"id":       43,
					"kind":     "show",
					"name":     "Severance",
					"state":    "asked",
					"seasons":  []int{1, 2},
					"download": nil,
				},
			},
		})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok")
	asks, err := c.ListAsks(context.Background(), "approved")
	if err != nil {
		t.Fatalf("ListAsks error: %v", err)
	}
	if gotQuery != "limit=200&state=approved" {
		t.Fatalf("query = %q, want limit=200&state=approved", gotQuery)
	}
	if len(asks) != 2 {
		t.Fatalf("len(asks) = %d, want 2", len(asks))
	}
	if !asks[0].HasActiveDownload() {
		t.Error("expected ask 42 to report active download from step.kind=downloading")
	}
	if asks[1].HasActiveDownload() {
		t.Error("expected ask 43 to report no active download")
	}

	if !(Ask{Download: json.RawMessage(`{"pct":50}`)}).HasActiveDownload() {
		t.Error("expected non-null download payload to report active download")
	}
	if !(Ask{Step: &AskStep{Kind: "importing"}}).HasActiveDownload() {
		t.Error("expected step.kind=importing to report active download")
	}
}

func TestWatchEvents(t *testing.T) {
	input := strings.Join([]string{
		"",
		"not-json",
		`{"id":1,"delivery":"abc"}`,
		`{"event":"request.made","id":10,"delivery":"d1","payload":{"ask_id":5}}`,
		`{"event":"request.approved","id":11,"delivery":"d2","payload":{"ask_id":5}}`,
		"",
	}, "\n")

	var got []EventLine
	WatchEvents(context.Background(), strings.NewReader(input), func(ev EventLine) {
		got = append(got, ev)
	})
	if len(got) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(got), got)
	}
	if got[0].Event != "request.made" || got[0].ID != 10 {
		t.Errorf("ev[0] = %+v", got[0])
	}
	if got[1].Event != "request.approved" || got[1].ID != 11 {
		t.Errorf("ev[1] = %+v", got[1])
	}
}

func TestWatchedByAnyone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/library/watched-by-anyone" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "titles": []int64{10, 42}})
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok")
	got, err := c.WatchedByAnyone(context.Background())
	if err != nil {
		t.Fatalf("WatchedByAnyone error: %v", err)
	}
	if !got.Enabled || len(got.Titles) != 2 || got.Titles[0] != 10 || got.Titles[1] != 42 {
		t.Fatalf("unexpected response: %+v", got)
	}
}

func TestManualImportClientTimeout(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", "tok")
	if c.api.Timeout != 10*time.Second {
		t.Fatalf("api.Timeout = %v, want 10s", c.api.Timeout)
	}
	if c.imp.Timeout < 5*time.Minute {
		t.Fatalf("imp.Timeout = %v, want >= 5m", c.imp.Timeout)
	}
}

func TestGetTitleDecodesKeepUpToDate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/titles/1":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "kind": "movie", "name": "Kept", "keep_up_to_date": true})
		case "/api/v1/titles/2":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 2, "kind": "movie", "name": "Paused", "keep_up_to_date": false})
		case "/api/v1/titles/3":
			_ = json.NewEncoder(w).Encode(map[string]any{"title": map[string]any{"id": 3, "kind": "show", "name": "Nested", "keep_up_to_date": false}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(srv.URL, "tok")
	s1, err := c.GetTitle(context.Background(), 1)
	if err != nil || s1.KeepUpToDate == nil || !*s1.KeepUpToDate {
		t.Fatalf("title 1 = %+v err=%v, want keep_up_to_date=true", s1, err)
	}
	s2, err := c.GetTitle(context.Background(), 2)
	if err != nil || s2.KeepUpToDate == nil || *s2.KeepUpToDate {
		t.Fatalf("title 2 = %+v err=%v, want keep_up_to_date=false", s2, err)
	}
	s3, err := c.GetTitle(context.Background(), 3)
	if err != nil || s3.KeepUpToDate == nil || *s3.KeepUpToDate {
		t.Fatalf("title 3 = %+v err=%v, want keep_up_to_date=false", s3, err)
	}
}
