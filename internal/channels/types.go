package channels

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// FlexBool unmarshals JSON booleans, numeric flags (0/1), or null.
// Channels DVR encodes Hidden as 1 in /devices and true in /devices/*/guide.
type FlexBool bool

func (b *FlexBool) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*b = false
		return nil
	}
	if bytes.Equal(trimmed, []byte("true")) {
		*b = true
		return nil
	}
	if bytes.Equal(trimmed, []byte("false")) {
		*b = false
		return nil
	}
	if n, err := strconv.ParseInt(string(trimmed), 10, 64); err == nil {
		*b = n != 0
		return nil
	}
	return fmt.Errorf("invalid FlexBool %q", string(trimmed))
}

// Status is returned by GET /status.
type Status struct {
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	OS           string          `json:"os"`
	Arch         string          `json:"arch"`
	Booted       bool            `json:"booted"`
	Subscription string          `json:"subscription"`
	Features     map[string]bool `json:"features"`
}

// DVRInfo is returned by GET /dvr.
type DVRInfo struct {
	Enabled  bool              `json:"enabled"`
	Status   string            `json:"status"`
	Busy     bool              `json:"busy"`
	Activity map[string]string `json:"activity,omitempty"`
	Path     string            `json:"path"`
	Guide    struct {
		NumLineups int   `json:"num_lineups"`
		NumShows   int   `json:"num_shows"`
		NumAirings int   `json:"num_airings"`
		UpdatedAt  int64 `json:"updated_at"`
	} `json:"guide"`
	Stats struct {
		Groups int `json:"groups"`
		Files  int `json:"files"`
		Jobs   int `json:"jobs"`
		Rules  int `json:"rules"`
	} `json:"stats"`
}

// Lineups maps lineup/device ID (e.g. "10C06D6C", "M3U-Tunarr") to EPG source name.
type Lineups map[string]string

// DeviceChannel is one channel entry nested inside GET /devices.
type DeviceChannel struct {
	GuideNumber string   `json:"GuideNumber"`
	Hidden      FlexBool `json:"Hidden,omitempty"`
	Disabled    FlexBool `json:"Disabled,omitempty"`
}

// Device describes a tuner/source lineup returned by GET /devices.
type Device struct {
	DeviceID     string          `json:"DeviceID"`
	FriendlyName string          `json:"FriendlyName"`
	Disabled     FlexBool        `json:"Disabled,omitempty"`
	Channels     []DeviceChannel `json:"Channels,omitempty"`
}

// GuideChannelEntry is one channel block returned by GET /devices/{id}/guide.
type GuideChannelEntry struct {
	Channel struct {
		Number  string   `json:"Number"`
		Name    string   `json:"Name"`
		Station string   `json:"Station"`
		Hidden  FlexBool `json:"Hidden,omitempty"`
	} `json:"Channel"`
	Airings []Airing `json:"Airings"`
}

// GuideGroup is one entry returned by GET /dvr/guide/search/groups.
type GuideGroup struct {
	ID         string   `json:"ID"`
	Name       string   `json:"Name"`
	SeriesID   string   `json:"SeriesID"`
	Image      string   `json:"Image"`
	Categories []string `json:"Categories"`
}

// Airing represents one broadcast airing from guide search, show airings, or a job.
type Airing struct {
	Source        string          `json:"Source"`
	Channel       string          `json:"Channel"`
	Channels      []string        `json:"Channels,omitempty"`
	OriginalDate  string          `json:"OriginalDate,omitempty"`
	Time          int64           `json:"Time"`
	Duration      int64           `json:"Duration"`
	Title         string          `json:"Title"`
	EventTitle    string          `json:"EventTitle,omitempty"`
	EpisodeTitle  string          `json:"EpisodeTitle,omitempty"`
	Summary       string          `json:"Summary,omitempty"`
	FullSummary   string          `json:"FullSummary,omitempty"`
	Image         string          `json:"Image,omitempty"`
	Categories    []string        `json:"Categories,omitempty"`
	Genres        []string        `json:"Genres,omitempty"`
	Tags          []string        `json:"Tags,omitempty"`
	SeriesID      string          `json:"SeriesID,omitempty"`
	ProgramID     string          `json:"ProgramID,omitempty"`
	SeasonNumber  int             `json:"SeasonNumber,omitempty"`
	EpisodeNumber int             `json:"EpisodeNumber,omitempty"`
	ReleaseYear   int             `json:"ReleaseYear,omitempty"`
	ContentRating string          `json:"ContentRating,omitempty"`
	TeamIDs       []string        `json:"TeamIDs,omitempty"`
	SearchScore   float64         `json:"SearchScore,omitempty"`
	Raw           json.RawMessage `json:"Raw,omitempty"`
}

// Job is a scheduled recording from GET /dvr/jobs.
type Job struct {
	ID           string   `json:"ID"`
	Name         string   `json:"Name"`
	Time         int64    `json:"Time"`
	Duration     int64    `json:"Duration"`
	Channels     []string `json:"Channels"`
	Channel      string   `json:"Channel"`
	RuleID       string   `json:"RuleID"`
	FileID       string   `json:"FileID"`
	Skipped      bool     `json:"Skipped"`
	Failed       bool     `json:"Failed"`
	Dead         bool     `json:"Dead"`
	Error        string   `json:"Error"`
	PaddingStart int64    `json:"PaddingStart,omitempty"`
	PaddingEnd   int64    `json:"PaddingEnd,omitempty"`
	UpdatedAt    int64    `json:"UpdatedAt,omitempty"`
	Airing       Airing   `json:"Airing"`
}

// Rule is a Channels DVR pass/rule from GET /dvr/rules.
type Rule struct {
	ID           string            `json:"ID"`
	Name         string            `json:"Name"`
	Image        string            `json:"Image,omitempty"`
	EQ           map[string]string `json:"EQ,omitempty"`
	IN           map[string]any    `json:"IN,omitempty"`
	NE           map[string]string `json:"NE,omitempty"`
	NI           map[string]any    `json:"NI,omitempty"`
	NumJobs      int               `json:"NumJobs"`
	KeepNum      int               `json:"KeepNum"`
	KeepOnly     string            `json:"KeepOnly"`
	PaddingStart int64             `json:"PaddingStart"`
	PaddingEnd   int64             `json:"PaddingEnd"`
	Paused       bool              `json:"Paused"`
	Priority     int               `json:"Priority"`
	Duplicates   bool              `json:"Duplicates"`
	Rerecord     bool              `json:"Rerecord"`
	Limit        int               `json:"Limit"`
	UpdatedAt    int64             `json:"UpdatedAt,omitempty"`
}

// NewJobRequest is the payload for POST /dvr/jobs/new.
type NewJobRequest struct {
	Name         string   `json:"Name"`
	Time         int64    `json:"Time"`
	Duration     int64    `json:"Duration"`
	Channels     []string `json:"Channels"`
	PaddingStart int64    `json:"PaddingStart,omitempty"`
	PaddingEnd   int64    `json:"PaddingEnd,omitempty"`
	Airing       Airing   `json:"Airing"`
}

// NewRuleRequest is the payload for POST /dvr/rules/new.
type NewRuleRequest struct {
	Name         string              `json:"Name"`
	Image        string              `json:"Image,omitempty"`
	EQ           map[string]string   `json:"EQ,omitempty"`
	IN           map[string][]string `json:"IN,omitempty"`
	PaddingStart int64               `json:"PaddingStart"`
	PaddingEnd   int64               `json:"PaddingEnd"`
	Priority     int                 `json:"Priority"`
	KeepNum      int                 `json:"KeepNum"`
	KeepOnly     string              `json:"KeepOnly"`
	Duplicates   bool                `json:"Duplicates"`
}

type showAiringsResponse struct {
	Airings []Airing `json:"airings"`
}

// DVRFile represents a recorded file from GET /dvr/files or /dvr/files/{id}.
type DVRFile struct {
	ID                     string    `json:"ID"`
	JobID                  string    `json:"JobID,omitempty"`
	RuleID                 string    `json:"RuleID,omitempty"`
	Path                   string    `json:"Path"`
	Completed              bool      `json:"Completed"`
	Processed              bool      `json:"Processed"`
	Corrupted              bool      `json:"Corrupted"`
	Cancelled              bool      `json:"Cancelled"`
	Deleted                bool      `json:"Deleted"`
	Watched                bool      `json:"Watched,omitempty"`
	Favorited              bool      `json:"Favorited,omitempty"`
	Duration               float64   `json:"Duration"`
	CreatedAt              int64     `json:"CreatedAt"`
	UpdatedAt              int64     `json:"UpdatedAt"`
	Commercials            []float64 `json:"Commercials,omitempty"`
	CommercialDetectSource string    `json:"CommercialDetectSource,omitempty"`
	Airing                 Airing    `json:"Airing"`
}

// IsPartial reports whether Channels DVR marked the recording corrupted or cancelled mid-recording.
func (f DVRFile) IsPartial() bool {
	return f.Corrupted || f.Cancelled
}

// FileProcessingActive reports whether Channels DVR currently has an active
// post-recording or commercial-detection job (e.g. "4-avprocessor-0-file1" or
// "4-comskip-detect-0-file1") running for fileID.
func FileProcessingActive(activity map[string]string, fileID string) bool {
	if fileID == "" || len(activity) == 0 {
		return false
	}
	suffix := "-file" + fileID
	for k := range activity {
		if strings.HasSuffix(k, suffix) {
			return true
		}
	}
	return false
}
