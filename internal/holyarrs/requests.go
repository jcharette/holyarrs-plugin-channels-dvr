package holyarrs

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// AskWho identifies a requester on GET /api/v1/asks.
type AskWho struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// AskEpisodes identifies specific episodes requested within a season.
type AskEpisodes struct {
	Season   int   `json:"season"`
	Episodes []int `json:"episodes"`
}

// AskStep describes where an approved request currently sits in HolyArrs.
type AskStep struct {
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
}

// Ask represents one request returned by GET /api/v1/asks.
type Ask struct {
	ID          int64           `json:"id"`
	Kind        string          `json:"kind"`
	TMDBID      string          `json:"tmdb_id"`
	Name        string          `json:"name"`
	Year        *int            `json:"year,omitempty"`
	State       string          `json:"state"`
	StateLabel  string          `json:"state_label"`
	TitleID     *int64          `json:"title_id,omitempty"`
	Seasons     []int           `json:"seasons"`
	SeasonWords string          `json:"season_words,omitempty"`
	Episodes    []AskEpisodes   `json:"episodes"`
	FutureOnly  bool            `json:"future_only"`
	FourK       bool            `json:"four_k"`
	Quality     string          `json:"quality"`
	QualityName string          `json:"quality_name"`
	AskedBy     AskWho          `json:"asked_by"`
	AskedAt     time.Time       `json:"asked_at"`
	DecidedAt   *time.Time      `json:"decided_at,omitempty"`
	Step        *AskStep        `json:"step,omitempty"`
	Download    json.RawMessage `json:"download,omitempty"`
	Problem     string          `json:"problem,omitempty"`
}

// HasActiveDownload reports whether the ask already has an in-flight download or import.
func (a Ask) HasActiveDownload() bool {
	trimmed := bytes.TrimSpace(a.Download)
	if len(trimmed) > 0 && string(trimmed) != "null" {
		return true
	}
	if a.Step != nil && (a.Step.Kind == "downloading" || a.Step.Kind == "importing") {
		return true
	}
	return false
}

// ListAsks fetches requests from GET /api/v1/asks, optionally filtered by state.
func (c *Client) ListAsks(ctx context.Context, state string) ([]Ask, error) {
	path := "/api/v1/asks?limit=200"
	if st := strings.TrimSpace(state); st != "" {
		path += "&state=" + url.QueryEscape(st)
	}
	var resp struct {
		Asks []Ask `json:"asks"`
	}
	if err := c.doJSONLimit(ctx, c.api, http.MethodGet, path, 4<<20, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Asks == nil {
		return []Ask{}, nil
	}
	return resp.Asks, nil
}
