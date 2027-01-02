package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
)

// ActivityEntry is one human-readable plugin log event shown in the Activity tab.
type ActivityEntry struct {
	Time    int64  `json:"time"`
	Level   string `json:"level"`
	Message string `json:"message"`
	Details string `json:"details,omitempty"`
}

type activityLog struct {
	mu      sync.RWMutex
	limit   int
	entries []ActivityEntry
}

func newActivityLog(limit int) *activityLog {
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	return &activityLog{
		limit:   limit,
		entries: make([]ActivityEntry, 0, limit),
	}
}

func (l *activityLog) add(e ActivityEntry) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.entries) >= l.limit {
		copy(l.entries, l.entries[1:])
		l.entries[len(l.entries)-1] = e
		return
	}
	l.entries = append(l.entries, e)
}

func (l *activityLog) list() []ActivityEntry {
	if l == nil {
		return []ActivityEntry{}
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]ActivityEntry, len(l.entries))
	for i := range l.entries {
		out[i] = l.entries[len(l.entries)-1-i]
	}
	return out
}

func (l *activityLog) wrap(inner slog.Handler) slog.Handler {
	return &activityHandler{log: l, inner: inner}
}

type activityHandler struct {
	log   *activityLog
	inner slog.Handler
	attrs []slog.Attr
	group string
}

func (h *activityHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level) || level >= slog.LevelInfo
}

func (h *activityHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Level >= slog.LevelInfo {
		parts := make([]string, 0, len(h.attrs)+r.NumAttrs())
		for _, a := range h.attrs {
			if s := formatActivityAttr(h.group, a); s != "" {
				parts = append(parts, s)
			}
		}
		r.Attrs(func(a slog.Attr) bool {
			if s := formatActivityAttr(h.group, a); s != "" {
				parts = append(parts, s)
			}
			return true
		})
		h.log.add(ActivityEntry{
			Time:    r.Time.Unix(),
			Level:   r.Level.String(),
			Message: sanitizeActivityText(r.Message),
			Details: strings.Join(parts, " · "),
		})
	}
	return h.inner.Handle(ctx, r)
}

func (h *activityHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	merged = append(merged, h.attrs...)
	merged = append(merged, attrs...)
	return &activityHandler{
		log:   h.log,
		inner: h.inner.WithAttrs(attrs),
		attrs: merged,
		group: h.group,
	}
}

func (h *activityHandler) WithGroup(name string) slog.Handler {
	grp := name
	if h.group != "" && name != "" {
		grp = h.group + "." + name
	}
	return &activityHandler{
		log:   h.log,
		inner: h.inner.WithGroup(name),
		attrs: h.attrs,
		group: grp,
	}
}

func formatActivityAttr(group string, a slog.Attr) string {
	a.Value = a.Value.Resolve()
	if a.Equal(slog.Attr{}) {
		return ""
	}
	key := a.Key
	if group != "" && key != "" {
		key = group + "." + key
	}
	return fmt.Sprintf("%s=%s", sanitizeActivityText(key), sanitizeActivityText(a.Value.String()))
}

func sanitizeActivityText(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(s)
}
