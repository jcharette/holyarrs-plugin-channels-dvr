package channels

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxStatusBytes = 1 << 20   // 1 MiB
	maxListBytes   = 8 << 20   // 8 MiB
	maxFilesBytes  = 16 << 20  // 16 MiB
	maxGuideBytes  = 128 << 20 // 128 MiB per device streamed guide
	maxSSELine     = 64 << 10
)

// Client communicates with a Channels DVR Server REST and SSE API.
// Outbound requests use http.ProxyFromEnvironment so HolyArrs' plugin sandbox proxy works.
type Client struct {
	baseURL   string
	http      *http.Client
	guideHTTP *http.Client
	sseHTTP   *http.Client
}

// NewClient constructs a Channels DVR API client targeting baseURL.
func NewClient(baseURL string) *Client {
	clean := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}
	return &Client{
		baseURL: clean,
		http: &http.Client{
			Transport: tr,
			Timeout:   10 * time.Second,
		},
		guideHTTP: &http.Client{
			Transport: tr,
			Timeout:   45 * time.Second,
		},
		sseHTTP: &http.Client{
			Transport: tr,
		},
	}
}

// BaseURL returns the configured server base URL.
func (c *Client) BaseURL() string { return c.baseURL }

func (c *Client) Status(ctx context.Context) (Status, error) {
	var out Status
	err := c.getJSON(ctx, "/status", maxStatusBytes, &out)
	return out, err
}

func (c *Client) DVRInfo(ctx context.Context) (DVRInfo, error) {
	var out DVRInfo
	err := c.getJSON(ctx, "/dvr", maxStatusBytes, &out)
	return out, err
}

func (c *Client) Lineups(ctx context.Context) (Lineups, error) {
	var out Lineups
	err := c.getJSON(ctx, "/dvr/lineups", maxStatusBytes, &out)
	if out == nil {
		out = Lineups{}
	}
	return out, err
}

func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var out []Device
	err := c.getJSON(ctx, "/devices", maxListBytes, &out)
	if out == nil {
		out = []Device{}
	}
	return out, err
}

// StreamDeviceGuide streams GET /devices/{id}/guide?duration=<sec> one channel
// block at a time and calls fn for each airing until fn returns false or EOF.
func (c *Client) StreamDeviceGuide(ctx context.Context, deviceID string, durationSec int64, fn func(Airing) bool) error {
	if err := validatePathID(deviceID); err != nil {
		return fmt.Errorf("device id: %w", err)
	}
	if durationSec <= 0 {
		durationSec = 48 * 3600
	}
	path := fmt.Sprintf("/devices/%s/guide?duration=%d", url.PathEscape(deviceID), durationSec)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.guideHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("channels dvr %s: HTTP %d", req.URL.Path, resp.StatusCode)
	}

	dec := json.NewDecoder(io.LimitReader(resp.Body, maxGuideBytes))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("decode guide start: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '[' {
		return fmt.Errorf("unexpected guide token %v", tok)
	}
	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var entry GuideChannelEntry
		if err := dec.Decode(&entry); err != nil {
			return fmt.Errorf("decode guide entry: %w", err)
		}
		if bool(entry.Channel.Hidden) {
			continue
		}
		for _, a := range entry.Airings {
			if a.Channel == "" {
				a.Channel = entry.Channel.Number
			}
			if !fn(a) {
				return nil
			}
		}
	}
	return nil
}

func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	var out []Job
	err := c.getJSON(ctx, "/dvr/jobs", maxListBytes, &out)
	if out == nil {
		out = []Job{}
	}
	return out, err
}

func (c *Client) Rules(ctx context.Context) ([]Rule, error) {
	var out []Rule
	err := c.getJSON(ctx, "/dvr/rules", maxListBytes, &out)
	if out == nil {
		out = []Rule{}
	}
	return out, err
}

func (c *Client) Files(ctx context.Context) ([]DVRFile, error) {
	var out []DVRFile
	err := c.getJSON(ctx, "/dvr/files", maxFilesBytes, &out)
	if out == nil {
		out = []DVRFile{}
	}
	return out, err
}

func (c *Client) File(ctx context.Context, fileID string) (DVRFile, error) {
	if err := validatePathID(fileID); err != nil {
		return DVRFile{}, fmt.Errorf("file id: %w", err)
	}
	var out DVRFile
	err := c.getJSON(ctx, "/dvr/files/"+url.PathEscape(fileID), maxStatusBytes, &out)
	return out, err
}

func (c *Client) SearchGroups(ctx context.Context, query string) ([]GuideGroup, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []GuideGroup{}, nil
	}
	var out []GuideGroup
	path := "/dvr/guide/search/groups?q=" + url.QueryEscape(q)
	err := c.getJSON(ctx, path, maxListBytes, &out)
	if out == nil {
		out = []GuideGroup{}
	}
	return out, err
}

func (c *Client) SearchAirings(ctx context.Context, query string) ([]Airing, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []Airing{}, nil
	}
	var out []Airing
	path := "/dvr/guide/search/airings?q=" + url.QueryEscape(q)
	err := c.getJSON(ctx, path, maxListBytes, &out)
	if out == nil {
		out = []Airing{}
	}
	return out, err
}

func (c *Client) ShowAirings(ctx context.Context, seriesID string) ([]Airing, error) {
	if err := validatePathID(seriesID); err != nil {
		return nil, fmt.Errorf("series id: %w", err)
	}
	var out showAiringsResponse
	path := "/dvr/guide/airings/" + url.PathEscape(seriesID)
	err := c.getJSON(ctx, path, maxListBytes, &out)
	if out.Airings == nil {
		out.Airings = []Airing{}
	}
	return out.Airings, err
}

func (c *Client) ScheduleJob(ctx context.Context, req NewJobRequest) (Job, error) {
	var out Job
	err := c.postJSON(ctx, "/dvr/jobs/new", req, maxStatusBytes, &out)
	return out, err
}

func (c *Client) CreateRule(ctx context.Context, req NewRuleRequest) (Rule, error) {
	var out Rule
	err := c.postJSON(ctx, "/dvr/rules/new", req, maxStatusBytes, &out)
	return out, err
}

func (c *Client) DeleteJob(ctx context.Context, jobID string) error {
	if err := validatePathID(jobID); err != nil {
		return fmt.Errorf("job id: %w", err)
	}
	return c.deletePath(ctx, "/dvr/jobs/"+url.PathEscape(jobID))
}

func (c *Client) DeleteRule(ctx context.Context, ruleID string) error {
	if err := validatePathID(ruleID); err != nil {
		return fmt.Errorf("rule id: %w", err)
	}
	return c.deletePath(ctx, "/dvr/rules/"+url.PathEscape(ruleID))
}

// WatchEvents subscribes to /dvr/events/subscribe and invokes onEvent for each
// non-hello SSE JSON payload until ctx is canceled.
func (c *Client) WatchEvents(ctx context.Context, onEvent func(eventType string)) {
	backoff := 2 * time.Second
	const maxBackoff = 60 * time.Second

	for ctx.Err() == nil {
		err := c.streamEvents(ctx, onEvent)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			backoff = 2 * time.Second
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (c *Client) streamEvents(ctx context.Context, onEvent func(eventType string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/dvr/events/subscribe", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.sseHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("sse status %d", resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 4096), maxSSELine)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if line == "" || line[0] != '{' {
			continue
		}
		var ev struct {
			Type string `json:"Type"`
		}
		if json.Unmarshal([]byte(line), &ev) == nil && ev.Type != "" && ev.Type != "hello" {
			if onEvent != nil {
				onEvent(ev.Type)
			}
		}
	}
	return sc.Err()
}

func (c *Client) getJSON(ctx context.Context, path string, limit int64, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	return c.doJSON(req, limit, dst)
}

func (c *Client) postJSON(ctx context.Context, path string, body any, limit int64, dst any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.doJSON(req, limit, dst)
}

func (c *Client) deletePath(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("channels dvr %s: HTTP %d", path, resp.StatusCode)
	}
	return nil
}

// DeleteFile moves a recorded file to Channels DVR's trash (never empties trash).
func (c *Client) DeleteFile(ctx context.Context, fileID string) error {
	if err := validatePathID(fileID); err != nil {
		return fmt.Errorf("file id: %w", err)
	}
	return c.deletePath(ctx, "/dvr/files/"+url.PathEscape(fileID))
}

// MarkFileWatched marks a Channels DVR recording as watched.
func (c *Client) MarkFileWatched(ctx context.Context, fileID string) error {
	if err := validatePathID(fileID); err != nil {
		return fmt.Errorf("file id: %w", err)
	}
	return c.putEmpty(ctx, "/dvr/files/"+url.PathEscape(fileID)+"/watch")
}

// MarkFileUnwatched marks a Channels DVR recording as unwatched.
func (c *Client) MarkFileUnwatched(ctx context.Context, fileID string) error {
	if err := validatePathID(fileID); err != nil {
		return fmt.Errorf("file id: %w", err)
	}
	return c.deletePath(ctx, "/dvr/files/"+url.PathEscape(fileID)+"/watch")
}

func (c *Client) putEmpty(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("channels dvr %s: HTTP %d", path, resp.StatusCode)
	}
	return nil
}

// RedetectCommercials asks Channels DVR to re-run commercial detection on fileID.
func (c *Client) RedetectCommercials(ctx context.Context, fileID string) error {
	if err := validatePathID(fileID); err != nil {
		return fmt.Errorf("file id: %w", err)
	}
	return c.postEmpty(ctx, "/dvr/files/"+url.PathEscape(fileID)+"/comskip")
}

func (c *Client) postEmpty(ctx context.Context, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, nil)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("channels dvr %s: HTTP %d", path, resp.StatusCode)
	}
	return nil
}

func (c *Client) doJSON(req *http.Request, limit int64, dst any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("channels dvr response exceeded %d bytes", limit)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("channels dvr %s: HTTP %d", req.URL.Path, resp.StatusCode)
	}
	if dst == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decode %s: %w", req.URL.Path, err)
	}
	return nil
}

func validatePathID(id string) error {
	if id == "" || len(id) > 128 {
		return errors.New("invalid id length")
	}
	if strings.Contains(id, "..") || strings.ContainsAny(id, "/\\\x00\r\n\t") {
		return errors.New("invalid characters in id")
	}
	return nil
}
