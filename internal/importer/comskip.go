package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
)

// CommercialSegment represents one detected commercial break in seconds.
type CommercialSegment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// WebhookPayload is the JSON body POSTed to post_import_webhook_url after import.
type WebhookPayload struct {
	Event                  string              `json:"event"`
	FileID                 string              `json:"file_id"`
	Title                  string              `json:"title"`
	TitleID                int64               `json:"title_id,omitempty"`
	Kind                   string              `json:"kind,omitempty"`
	Season                 int                 `json:"season,omitempty"`
	Episode                int                 `json:"episode,omitempty"`
	SourcePath             string              `json:"source_path"`
	TargetPath             string              `json:"target_path"`
	DurationSec            float64             `json:"duration_sec,omitempty"`
	CommercialDetectSource string              `json:"commercial_detect_source,omitempty"`
	Commercials            []CommercialSegment `json:"commercials"`
	EDL                    string              `json:"edl,omitempty"`
	FFMeta                 string              `json:"ffmeta,omitempty"`
}

// ParseCommercials pairs raw Channels DVR float timestamps [start, end, ...]
// into sorted, merged, valid commercial break segments.
func ParseCommercials(raw []float64) []CommercialSegment {
	if len(raw) < 2 {
		return nil
	}
	segs := make([]CommercialSegment, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		s, e := raw[i], raw[i+1]
		if math.IsNaN(s) || math.IsInf(s, 0) || math.IsNaN(e) || math.IsInf(e, 0) {
			continue
		}
		if s < 0 {
			s = 0
		}
		if e <= s {
			continue
		}
		segs = append(segs, CommercialSegment{Start: s, End: e})
	}
	if len(segs) == 0 {
		return nil
	}
	slices.SortFunc(segs, func(a, b CommercialSegment) int {
		if a.Start < b.Start {
			return -1
		}
		if a.Start > b.Start {
			return 1
		}
		if a.End < b.End {
			return -1
		}
		if a.End > b.End {
			return 1
		}
		return 0
	})
	merged := segs[:1]
	for _, cur := range segs[1:] {
		last := &merged[len(merged)-1]
		if cur.Start <= last.End {
			if cur.End > last.End {
				last.End = cur.End
			}
			continue
		}
		merged = append(merged, cur)
	}
	return merged
}

// TotalCommercialSec sums the duration of all commercial breaks in seconds.
func TotalCommercialSec(segs []CommercialSegment) float64 {
	var total float64
	for _, s := range segs {
		if s.End > s.Start {
			total += s.End - s.Start
		}
	}
	return total
}

// FormatEDL emits MPlayer/Kodi EDL commercial skip lines (action 0 = cut).
func FormatEDL(segs []CommercialSegment) string {
	if len(segs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range segs {
		fmt.Fprintf(&b, "%.2f\t%.2f\t0\n", s.Start, s.End)
	}
	return b.String()
}

// FormatFFMeta emits an FFmpeg ;FFMETADATA1 chapter file marking alternating
// Program and Commercial segments across [0, max(durationSec, last.End)].
func FormatFFMeta(title string, durationSec float64, segs []CommercialSegment) string {
	if len(segs) == 0 {
		return ""
	}
	total := durationSec
	if last := segs[len(segs)-1].End; last > total {
		total = last
	}
	var b strings.Builder
	b.WriteString(";FFMETADATA1\n")
	if t := strings.TrimSpace(title); t != "" {
		b.WriteString("title=")
		b.WriteString(escapeFFMeta(t))
		b.WriteByte('\n')
	}

	writeChapter := func(startSec, endSec float64, label string) {
		startMs := int64(math.Round(startSec * 1000))
		endMs := int64(math.Round(endSec * 1000))
		if endMs <= startMs {
			return
		}
		fmt.Fprintf(&b, "\n[CHAPTER]\nTIMEBASE=1/1000\nSTART=%d\nEND=%d\ntitle=%s\n", startMs, endMs, escapeFFMeta(label))
	}

	cursor := 0.0
	progNum := 1
	commNum := 1
	for _, s := range segs {
		if s.Start > cursor {
			writeChapter(cursor, s.Start, fmt.Sprintf("Program %d", progNum))
			progNum++
		}
		writeChapter(s.Start, s.End, fmt.Sprintf("Commercial %d", commNum))
		commNum++
		cursor = s.End
	}
	if total > cursor {
		writeChapter(cursor, total, fmt.Sprintf("Program %d", progNum))
	}
	return b.String()
}

func escapeFFMeta(s string) string {
	return strings.NewReplacer(
		`\`, `\\`,
		`=`, `\=`,
		`;`, `\;`,
		`#`, `\#`,
		"\r", " ",
		"\n", `\n`,
	).Replace(s)
}

func sendWebhook(ctx context.Context, webhookURL string, payload WebhookPayload) error {
	if payload.Commercials == nil {
		payload.Commercials = []CommercialSegment{}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			Proxy: http.ProxyFromEnvironment,
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return nil
}
