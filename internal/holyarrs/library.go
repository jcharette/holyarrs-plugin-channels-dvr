package holyarrs

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// TitleQuality describes the video quality reported by HolyArrs on a file.
type TitleQuality struct {
	Resolution int    `json:"resolution"`
	Source     string `json:"source"`
	Codec      string `json:"codec"`
}

// CopyFile is a simplified media file returned by GET /api/v1/titles/{id}/copies
// or nested in GET /api/v1/titles/{id}/episodes?files=1.
type CopyFile struct {
	ID           int64        `json:"ID"`
	Protected    bool         `json:"Protected"`
	SlotIDs      []int64      `json:"SlotIDs"`
	VersionID    int64        `json:"VersionID"`
	RelativePath string       `json:"RelativePath"`
	Size         int64        `json:"Size"`
	Quality      TitleQuality `json:"Quality"`
	State        string       `json:"State"`
}

// BriefSlot is one movie slot's state in GET /api/v1/titles?brief=1.
type BriefSlot struct {
	State string `json:"state"`
}

// BriefTitle is one entry returned by GET /api/v1/titles?brief=1.
type BriefTitle struct {
	ID    int64       `json:"id"`
	Kind  string      `json:"kind"`
	Name  string      `json:"name"`
	Slots []BriefSlot `json:"slots"`
}

// CopyVersion is a simplified version returned by GET /api/v1/titles/{id}/copies.
type CopyVersion struct {
	ID           int64 `json:"id"`
	IsMain       bool  `json:"is_main"`
	Main         bool  `json:"main"`
	SlotID       int64 `json:"slot_id"`
	KeepUpToDate *bool `json:"keep_up_to_date,omitempty"`
	LookOnly     bool  `json:"look_only,omitempty"`
}

// TitleCopies is the response of GET /api/v1/titles/{id}/copies.
type TitleCopies struct {
	Files    []CopyFile    `json:"files"`
	Versions []CopyVersion `json:"versions"`
}

// EpisodeSlot describes a version slot inside GET /api/v1/titles/{id}/episodes.
type EpisodeSlot struct {
	ID           int64     `json:"id"`
	VersionID    int64     `json:"version_id"`
	State        string    `json:"state"`
	FileID       *int64    `json:"file_id"`
	FileMissing  bool      `json:"file_missing"`
	GoodEnough   bool      `json:"good_enough"`
	KeepUpToDate *bool     `json:"keep_up_to_date,omitempty"`
	File         *CopyFile `json:"file,omitempty"`
}

// EpisodeView is one episode returned by GET /api/v1/titles/{id}/episodes.
type EpisodeView struct {
	ID           int64         `json:"id"`
	Season       int           `json:"season"`
	Episode      int           `json:"episode"`
	KeepUpToDate bool          `json:"keep_up_to_date"`
	Dropped      bool          `json:"dropped,omitempty"`
	Slots        []EpisodeSlot `json:"slots"`
}

// ManualImportItem matches importer.ByHandItem on POST /api/v1/manual-import.
type ManualImportItem struct {
	Path    string `json:"path"`
	SlotID  int64  `json:"slot_id,omitempty"`
	TitleID int64  `json:"title_id,omitempty"`
	Season  *int   `json:"season,omitempty"`
	Episode *int   `json:"episode,omitempty"`
	Mode    string `json:"mode"`
	Replace bool   `json:"replace"`
}

// ManualImportResult matches importer.ByHandResult.
type ManualImportResult struct {
	Path     string `json:"path"`
	Outcome  string `json:"outcome"`
	PlacedBy string `json:"placed_by,omitempty"`
	Target   string `json:"target,omitempty"`
	TitleID  int64  `json:"title_id,omitempty"`
	SlotID   int64  `json:"slot_id,omitempty"`
	FileID   int64  `json:"file_id,omitempty"`
	Error    string `json:"error,omitempty"`
}

// ManualImportResponse is the response of POST /api/v1/manual-import.
type ManualImportResponse struct {
	Results []ManualImportResult `json:"results"`
	Placed  int                  `json:"placed"`
}

// SearchLibrary queries GET /api/v1/library/search?q=<query> for matching Library titles.
func (c *Client) SearchLibrary(ctx context.Context, query string) ([]TitleSummary, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []TitleSummary{}, nil
	}
	var resp struct {
		Titles []TitleSummary `json:"titles"`
	}
	if err := c.doJSON(ctx, c.api, http.MethodGet, "/api/v1/library/search?q="+url.QueryEscape(q), nil, &resp); err != nil {
		return nil, err
	}
	if resp.Titles == nil {
		return []TitleSummary{}, nil
	}
	return resp.Titles, nil
}

// GetTitleCopies fetches files and versions for a Library title.
func (c *Client) GetTitleCopies(ctx context.Context, titleID int64) (TitleCopies, error) {
	var out TitleCopies
	if err := c.doJSON(ctx, c.api, http.MethodGet, "/api/v1/titles/"+strconv.FormatInt(titleID, 10)+"/copies", nil, &out); err != nil {
		return TitleCopies{}, err
	}
	if out.Files == nil {
		out.Files = []CopyFile{}
	}
	if out.Versions == nil {
		out.Versions = []CopyVersion{}
	}
	return out, nil
}

// GetTitleEpisodes fetches episodes and their slot states for a Library show.
func (c *Client) GetTitleEpisodes(ctx context.Context, titleID int64) ([]EpisodeView, error) {
	var resp struct {
		Episodes []EpisodeView `json:"episodes"`
	}
	if err := c.doJSON(ctx, c.api, http.MethodGet, "/api/v1/titles/"+strconv.FormatInt(titleID, 10)+"/episodes", nil, &resp); err != nil {
		return nil, err
	}
	if resp.Episodes == nil {
		return []EpisodeView{}, nil
	}
	return resp.Episodes, nil
}

// GetTitleEpisodesWithFiles fetches episodes including attached file quality details.
func (c *Client) GetTitleEpisodesWithFiles(ctx context.Context, titleID int64) ([]EpisodeView, error) {
	var resp struct {
		Episodes []EpisodeView `json:"episodes"`
	}
	path := "/api/v1/titles/" + strconv.FormatInt(titleID, 10) + "/episodes?files=1"
	if err := c.doJSONLimit(ctx, c.api, http.MethodGet, path, 8<<20, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Episodes == nil {
		return []EpisodeView{}, nil
	}
	return resp.Episodes, nil
}

// ListTitlesBrief fetches all Library titles via GET /api/v1/titles?brief=1.
func (c *Client) ListTitlesBrief(ctx context.Context) ([]BriefTitle, error) {
	var resp struct {
		Titles []BriefTitle `json:"titles"`
	}
	if err := c.doJSONLimit(ctx, c.api, http.MethodGet, "/api/v1/titles?brief=1", 16<<20, nil, &resp); err != nil {
		return nil, err
	}
	if resp.Titles == nil {
		return []BriefTitle{}, nil
	}
	return resp.Titles, nil
}

// ManualImport asks HolyArrs to import one or more files from a plugin-granted folder.
func (c *Client) ManualImport(ctx context.Context, items []ManualImportItem) (ManualImportResponse, error) {
	var out ManualImportResponse
	body := struct {
		Items []ManualImportItem `json:"items"`
	}{Items: items}
	if err := c.doJSON(ctx, c.imp, http.MethodPost, "/api/v1/manual-import", body, &out); err != nil {
		return ManualImportResponse{}, err
	}
	return out, nil
}

// AnyoneWatched is the response of GET /api/v1/library/watched-by-anyone.
type AnyoneWatched struct {
	Enabled bool    `json:"enabled"`
	Titles  []int64 `json:"titles"`
}

// WatchedByAnyone fetches title IDs watched by any account on linked media servers.
func (c *Client) WatchedByAnyone(ctx context.Context) (AnyoneWatched, error) {
	var out AnyoneWatched
	if err := c.doJSONLimit(ctx, c.api, http.MethodGet, "/api/v1/library/watched-by-anyone", 4<<20, nil, &out); err != nil {
		return AnyoneWatched{}, err
	}
	if out.Titles == nil {
		out.Titles = []int64{}
	}
	return out, nil
}
