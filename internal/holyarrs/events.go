package holyarrs

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"
)

// EventLine is one JSON line delivered by HolyArrs on plugin stdin.
type EventLine struct {
	Event    string          `json:"event"`
	ID       int64           `json:"id,omitempty"`
	Delivery string          `json:"delivery"`
	At       time.Time       `json:"at"`
	Payload  json.RawMessage `json:"payload"`
}

// WatchEvents reads newline-delimited HolyArrs event lines from r until EOF or ctx cancellation.
func WatchEvents(ctx context.Context, r io.Reader, onEvent func(EventLine)) {
	if r == nil || onEvent == nil {
		return
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		if ctx.Err() != nil {
			return
		}
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev EventLine
		if err := json.Unmarshal([]byte(line), &ev); err != nil || ev.Event == "" {
			continue
		}
		onEvent(ev)
	}
}
