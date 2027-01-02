package holyarrs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRespBytes  = 4 << 20
	titleTTL      = 60 * time.Second
	maxTitleCache = 256
)

// ErrNoJob is returned when a hook long-poll answers 204.
var ErrNoJob = errors.New("no hook job")

// ErrRateLimited is returned when HolyArrs responds with HTTP 429 Too Many Requests.
var ErrRateLimited = errors.New("holyarrs rate limited")

// Viewer is the HolyArrs-verified identity attached to page file requests.
type Viewer struct {
	ID    int64 `json:"id"`
	Owner bool  `json:"owner"`
}

// Job is one work item returned by GET /api/v1/plugin-hooks/{hook}.
type Job struct {
	ID      string          `json:"id"`
	Op      string          `json:"op"`
	Payload json.RawMessage `json:"payload"`
}

// PageSidebar declares a suggested sidebar location.
type PageSidebar struct {
	Section       string `json:"section"`
	Heading       string `json:"heading,omitempty"`
	SectionWeight *int   `json:"section_weight,omitempty"`
	Weight        *int   `json:"weight,omitempty"`
}

// PageDecl declares a plugin page via PUT /api/v1/plugin-hooks/pages.
type PageDecl struct {
	ID       string       `json:"id"`
	Title    string       `json:"title"`
	File     string       `json:"file"`
	OnTitles []string     `json:"on_titles,omitempty"`
	Sidebar  *PageSidebar `json:"sidebar,omitempty"`
}

// Card is a Home widget or title-section card.
type Card struct {
	Title string    `json:"title"`
	Rows  []CardRow `json:"rows"`
}

// CardRow is one line inside a Card.
type CardRow struct {
	Value   string `json:"value,omitempty"`
	Text    string `json:"text"`
	Sub     string `json:"sub,omitempty"`
	TitleID int64  `json:"title_id,omitempty"`
	Link    string `json:"link,omitempty"`
}

// FeedAnswer is the response payload for a "pages" hook job.
type FeedAnswer struct {
	Status int    `json:"status"`
	Type   string `json:"type,omitempty"`
	Body   []byte `json:"body,omitempty"`
}

// TitleSummary holds the fields needed to match a HolyArrs library title.
type TitleSummary struct {
	ID           int64  `json:"id"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Year         int    `json:"year"`
	KeepUpToDate *bool  `json:"keep_up_to_date,omitempty"`
}

type titleCacheEntry struct {
	summary TitleSummary
	expires time.Time
}

// Client talks directly to HOLYARRS_PLUGIN_TARGET (bypassing outbound proxies).
type Client struct {
	baseURL string
	token   string
	api     *http.Client
	imp     *http.Client
	poll    *http.Client
	now     func() time.Time

	mu     sync.RWMutex
	titles map[int64]titleCacheEntry
}

// NewClient builds a direct HolyArrs API client.
func NewClient(baseURL, token string) *Client {
	tr := &http.Transport{
		Proxy:               nil, // never route loopback plugin target through outbound proxy
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		token:   strings.TrimSpace(token),
		api:     &http.Client{Transport: tr, Timeout: 10 * time.Second},
		imp:     &http.Client{Transport: tr, Timeout: 10 * time.Minute}, // synchronous copy fallback can take minutes for multi-GB files
		poll:    &http.Client{Transport: tr, Timeout: 35 * time.Second},
		now:     time.Now,
		titles:  make(map[int64]titleCacheEntry),
	}
}

func (c *Client) DeclarePages(ctx context.Context, pages []PageDecl) error {
	return c.doJSON(ctx, c.api, http.MethodPut, "/api/v1/plugin-hooks/pages", pages, nil)
}

func (c *Client) PutHomeWidget(ctx context.Context, card Card) error {
	return c.doJSON(ctx, c.api, http.MethodPut, "/api/v1/plugin-hooks/home-widget", card, nil)
}

func (c *Client) PollHook(ctx context.Context, hook string) (Job, time.Duration, error) {
	req, err := c.newReq(ctx, http.MethodGet, "/api/v1/plugin-hooks/"+hook, nil)
	if err != nil {
		return Job{}, 0, err
	}
	resp, err := c.poll.Do(req)
	if err != nil {
		return Job{}, 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		return Job{}, 0, ErrNoJob
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		wait := parseRetryAfter(resp.Header.Get("Retry-After"))
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return Job{}, wait, fmt.Errorf("hook %s rate limited (429)", hook)
	}
	data, err := readLimited(resp.Body, maxRespBytes)
	if err != nil {
		return Job{}, 0, err
	}
	if resp.StatusCode != http.StatusOK {
		return Job{}, 0, fmt.Errorf("hook %s poll: HTTP %d", hook, resp.StatusCode)
	}
	var j Job
	if err := json.Unmarshal(data, &j); err != nil {
		return Job{}, 0, fmt.Errorf("hook %s decode: %w", hook, err)
	}
	return j, 0, nil
}

func (c *Client) AnswerHook(ctx context.Context, hook, jobID string, data any, errMsg string) error {
	body := map[string]any{"job": jobID}
	if errMsg != "" {
		body["error"] = errMsg
	} else {
		body["data"] = data
	}
	return c.doJSON(ctx, c.api, http.MethodPost, "/api/v1/plugin-hooks/"+hook, body, nil)
}

func (c *Client) GetTitle(ctx context.Context, titleID int64) (TitleSummary, error) {
	if titleID <= 0 {
		return TitleSummary{}, errors.New("invalid title id")
	}
	now := c.now()
	c.mu.RLock()
	if ent, ok := c.titles[titleID]; ok && now.Before(ent.expires) {
		c.mu.RUnlock()
		return ent.summary, nil
	}
	c.mu.RUnlock()

	var raw struct {
		ID           int64  `json:"id"`
		Kind         string `json:"kind"`
		Name         string `json:"name"`
		Title        string `json:"title"`
		Year         int    `json:"year"`
		KeepUpToDate *bool  `json:"keep_up_to_date"`
		// Some HolyArrs title views nest core fields under "title".
		Inner *struct {
			ID   int64  `json:"id"`
			Kind string `json:"kind"`
			Name string `json:"name"`
			Year int    `json:"year"`
		} `json:"-"`
	}
	var body json.RawMessage
	if err := c.doJSON(ctx, c.api, http.MethodGet, "/api/v1/titles/"+strconv.FormatInt(titleID, 10), nil, &body); err != nil {
		return TitleSummary{}, err
	}
	_ = json.Unmarshal(body, &raw)

	sum := TitleSummary{
		ID:           raw.ID,
		Kind:         raw.Kind,
		Name:         raw.Name,
		Year:         raw.Year,
		KeepUpToDate: raw.KeepUpToDate,
	}
	if sum.Name == "" && raw.Title != "" {
		sum.Name = raw.Title
	}
	// Handle nested {"title": {"id": ..., "kind": ..., "name": ..., "year": ...}} responses.
	if sum.Name == "" {
		var nested struct {
			Title TitleSummary `json:"title"`
		}
		if json.Unmarshal(body, &nested) == nil && nested.Title.Name != "" {
			sum = nested.Title
		}
	}
	if sum.ID == 0 {
		sum.ID = titleID
	}

	c.mu.Lock()
	if len(c.titles) >= maxTitleCache {
		for k, v := range c.titles {
			if now.After(v.expires) || len(c.titles) >= maxTitleCache {
				delete(c.titles, k)
			}
			if len(c.titles) < maxTitleCache {
				break
			}
		}
	}
	c.titles[titleID] = titleCacheEntry{summary: sum, expires: now.Add(titleTTL)}
	c.mu.Unlock()
	return sum, nil
}

func (c *Client) newReq(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *Client) doJSON(ctx context.Context, client *http.Client, method, path string, body any, dst any) error {
	return c.doJSONLimit(ctx, client, method, path, maxRespBytes, body, dst)
}

func (c *Client) doJSONLimit(ctx context.Context, client *http.Client, method, path string, limit int64, body any, dst any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := c.newReq(ctx, method, path, reader)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := readLimited(resp.Body, limit)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return fmt.Errorf("%w: %s %s (HTTP 429)", ErrRateLimited, method, path)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("holyarrs %s %s: HTTP %d", method, path, resp.StatusCode)
	}
	if dst == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, dst)
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeded %d bytes", limit)
	}
	return data, nil
}

func parseRetryAfter(h string) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && s > 0 && s <= 120 {
		return time.Duration(s) * time.Second
	}
	return 2 * time.Second
}
