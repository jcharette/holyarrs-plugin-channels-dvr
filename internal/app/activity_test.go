package app

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/config"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
)

func TestActivityLogRingAndHandler(t *testing.T) {
	act := newActivityLog(2)
	var buf bytes.Buffer
	base := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})
	log := slog.New(act.wrap(base))

	log.Debug("ignore me")
	log.Info("first", "k", "1")
	log.With("comp", "imp").Warn("second", "file_id", "10")
	log.Error("third", "err", "boom\nline")

	got := act.list()
	if len(got) != 2 {
		t.Fatalf("len(list) = %d, want 2: %+v", len(got), got)
	}
	if got[0].Level != "ERROR" || got[0].Message != "third" || strings.Contains(got[0].Details, "\n") {
		t.Fatalf("unexpected newest entry: %+v", got[0])
	}
	if got[1].Level != "WARN" || got[1].Message != "second" || !strings.Contains(got[1].Details, "comp=imp") {
		t.Fatalf("unexpected second entry: %+v", got[1])
	}
}

func TestUpdateHomeWidgetDeduplicates(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/api/v1/plugin-hooks/home-widget" {
			calls.Add(1)
			w.WriteHeader(http.StatusOK)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cfg := config.Config{
		HolyArrsTarget: srv.URL,
		HolyArrsToken:  "tok",
		ChannelsURL:    "http://127.0.0.1:1",
	}
	a := New(cfg, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	now := time.Date(2027, 1, 2, 18, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }

	snap := channels.Snapshot{Connected: true}
	a.updateHomeWidget(context.Background(), snap)
	a.updateHomeWidget(context.Background(), snap)
	if calls.Load() != 1 {
		t.Fatalf("expected duplicate widget update to be skipped; calls=%d", calls.Load())
	}

	snap.Jobs = []channels.Job{{ID: "j1", Name: "Show", Time: now.Add(time.Hour).Unix(), Duration: 3600}}
	a.updateHomeWidget(context.Background(), snap)
	if calls.Load() != 2 {
		t.Fatalf("expected changed widget update to send; calls=%d", calls.Load())
	}
}

func TestRPCActivityOwnerOnly(t *testing.T) {
	cfg := config.Config{
		HolyArrsTarget: "http://127.0.0.1:1",
		HolyArrsToken:  "tok",
		ChannelsURL:    "http://127.0.0.1:1",
	}
	a := New(cfg, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	a.log.Info("auto-scheduled recording", "title", "Test")

	nonOwner, handled := a.handleRPC(context.Background(), "rpc/activity/cb1.js", &holyarrs.Viewer{ID: 2, Owner: false})
	if !handled || !strings.Contains(string(nonOwner.Body), `"ok":false`) {
		t.Fatalf("expected non-owner rejection, got handled=%v body=%s", handled, nonOwner.Body)
	}
	owner, handled := a.handleRPC(context.Background(), "rpc/activity/cb1.js", &holyarrs.Viewer{ID: 1, Owner: true})
	if !handled || !strings.Contains(string(owner.Body), "auto-scheduled recording") {
		t.Fatalf("expected owner entries, got handled=%v body=%s", handled, owner.Body)
	}
}
