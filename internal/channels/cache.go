package channels

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	searchTTL        = 5 * time.Minute
	maxSearchEntries = 256
	maxAiringRefs    = 1024
)

// Snapshot is an immutable point-in-time view of Channels DVR state.
type Snapshot struct {
	Connected bool      `json:"connected"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	Status    Status    `json:"status"`
	DVR       DVRInfo   `json:"dvr"`
	Lineups   Lineups   `json:"lineups"`
	Devices   []Device  `json:"devices,omitempty"`
	Jobs      []Job     `json:"jobs"`
	Rules     []Rule    `json:"rules"`
	Files     []DVRFile `json:"files"`
}

type searchEntry struct {
	airings []Airing
	expires time.Time
}

type airingRefEntry struct {
	airing Airing
	seenAt time.Time
}

// Cache holds a thread-safe snapshot of Channels DVR plus bounded TTL caches
// for guide searches and cached airing references used by recording actions.
type Cache struct {
	client *Client
	now    func() time.Time

	mu         sync.RWMutex
	snapshot   Snapshot
	searches   map[string]searchEntry
	airingRefs map[string]airingRefEntry
}

// NewCache creates a Cache backed by client.
func NewCache(client *Client) *Cache {
	return &Cache{
		client:     client,
		now:        time.Now,
		searches:   make(map[string]searchEntry),
		airingRefs: make(map[string]airingRefEntry),
	}
}

// Snapshot returns a copy of the latest cached Channels DVR snapshot.
func (c *Cache) Snapshot() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s := c.snapshot
	s.Jobs = slices.Clone(s.Jobs)
	s.Rules = slices.Clone(s.Rules)
	s.Files = slices.Clone(s.Files)
	if len(s.Devices) > 0 {
		devs := make([]Device, len(s.Devices))
		for i, d := range s.Devices {
			d.Channels = slices.Clone(d.Channels)
			devs[i] = d
		}
		s.Devices = devs
	}
	if s.Lineups != nil {
		cp := make(Lineups, len(s.Lineups))
		for k, v := range s.Lineups {
			cp[k] = v
		}
		s.Lineups = cp
	}
	return s
}

// Refresh fetches Status, DVRInfo, Lineups, Jobs, and Rules from Channels DVR.
func (c *Cache) Refresh(ctx context.Context) Snapshot {
	now := c.now()
	status, err := c.client.Status(ctx)
	if err != nil {
		c.mu.Lock()
		c.snapshot.Connected = false
		c.snapshot.Error = err.Error()
		c.snapshot.UpdatedAt = now
		snap := c.snapshot
		c.mu.Unlock()
		return snap
	}
	dvr, dvrErr := c.client.DVRInfo(ctx)
	lineups, _ := c.client.Lineups(ctx)
	devices, _ := c.client.Devices(ctx)
	jobs, jobsErr := c.client.Jobs(ctx)
	rules, rulesErr := c.client.Rules(ctx)
	files, filesErr := c.client.Files(ctx)

	snap := Snapshot{
		Connected: true,
		UpdatedAt: now,
		Status:    status,
		DVR:       dvr,
		Lineups:   lineups,
		Devices:   devices,
		Jobs:      jobs,
		Rules:     rules,
		Files:     files,
	}
	if dvrErr != nil || jobsErr != nil || rulesErr != nil || filesErr != nil {
		parts := make([]string, 0, 4)
		if dvrErr != nil {
			parts = append(parts, dvrErr.Error())
		}
		if jobsErr != nil {
			parts = append(parts, jobsErr.Error())
		}
		if rulesErr != nil {
			parts = append(parts, rulesErr.Error())
		}
		if filesErr != nil {
			parts = append(parts, filesErr.Error())
		}
		snap.Error = strings.Join(parts, "; ")
	}
	c.mu.Lock()
	c.snapshot = snap
	c.mu.Unlock()
	return snap
}

// SearchAirings returns cached guide airings for query or queries Channels DVR.
func (c *Cache) SearchAirings(ctx context.Context, query string) ([]Airing, error) {
	key := strings.ToLower(strings.TrimSpace(query))
	if key == "" {
		return []Airing{}, nil
	}
	now := c.now()
	c.mu.RLock()
	if ent, ok := c.searches[key]; ok && now.Before(ent.expires) {
		out := slices.Clone(ent.airings)
		c.mu.RUnlock()
		return out, nil
	}
	c.mu.RUnlock()

	airings, err := c.client.SearchAirings(ctx, query)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.searches) >= maxSearchEntries {
		c.evictSearchesLocked(now)
	}
	c.searches[key] = searchEntry{
		airings: slices.Clone(airings),
		expires: now.Add(searchTTL),
	}
	for _, a := range airings {
		c.rememberAiringLocked(a, now)
	}
	return airings, nil
}

// SearchTitleAirings resolves upcoming airings for a library movie or show by
// querying guide groups first (so FAST airings don't crowd out upcoming TMS
// movies) and merging ShowAirings for up to 5 matching groups.
func (c *Cache) SearchTitleAirings(ctx context.Context, query, kind string, year int) ([]Airing, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []Airing{}, nil
	}
	lk := strings.ToLower(strings.TrimSpace(kind))
	key := fmt.Sprintf("title|%s|%d|%s", lk, year, strings.ToLower(q))
	now := c.now()
	c.mu.RLock()
	if ent, ok := c.searches[key]; ok && now.Before(ent.expires) {
		out := slices.Clone(ent.airings)
		c.mu.RUnlock()
		return out, nil
	}
	c.mu.RUnlock()

	merged := make([]Airing, 0, 16)
	seenRef := make(map[string]bool)
	addAirings := func(list []Airing) {
		for _, a := range list {
			ref := AiringRef(a)
			if seenRef[ref] {
				continue
			}
			seenRef[ref] = true
			merged = append(merged, a)
		}
	}

	groups, grpErr := c.client.SearchGroups(ctx, q)
	if grpErr == nil {
		qLow := strings.ToLower(q)
		seenSID := make(map[string]bool)
		fetched := 0
		for _, g := range groups {
			if fetched >= 5 || ctx.Err() != nil {
				break
			}
			sid := g.SeriesID
			if sid == "" {
				sid = g.ID
			}
			if sid == "" || seenSID[sid] {
				continue
			}
			if !groupMatchesKind(g.Categories, lk) {
				continue
			}
			nameLow := strings.ToLower(g.Name)
			if !strings.Contains(nameLow, qLow) {
				continue
			}
			// Skip clearly wrong years for movie groups when both years are known.
			if lk == "movie" && year > 0 {
				if gy := parseTrailingYear(g.Name); gy > 0 && gy != year && absInt(gy-year) > 1 {
					continue
				}
			}
			seenSID[sid] = true
			if list, err := c.client.ShowAirings(ctx, sid); err == nil {
				addAirings(list)
			}
			fetched++
		}
	}

	// Fall back to direct airing search when group search found nothing.
	if len(merged) == 0 && ctx.Err() == nil {
		if list, err := c.client.SearchAirings(ctx, q); err == nil {
			addAirings(list)
		} else if grpErr != nil {
			return nil, err
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.searches) >= maxSearchEntries {
		c.evictSearchesLocked(now)
	}
	c.searches[key] = searchEntry{
		airings: slices.Clone(merged),
		expires: now.Add(searchTTL),
	}
	for _, a := range merged {
		c.rememberAiringLocked(a, now)
	}
	return merged, nil
}

func groupMatchesKind(cats []string, kind string) bool {
	if len(cats) == 0 {
		return true
	}
	hasMovie, hasShow := false, false
	for _, cat := range cats {
		lc := strings.ToLower(strings.TrimSpace(cat))
		if strings.Contains(lc, "sport") {
			return false
		}
		if lc == "movie" || lc == "feature film" || lc == "film" {
			hasMovie = true
		}
		if lc == "episode" || lc == "series" || lc == "tv show" || lc == "miniseries" {
			hasShow = true
		}
	}
	if kind == "movie" {
		return hasMovie
	}
	if kind == "show" || kind == "episode" {
		return !hasMovie || hasShow
	}
	return true
}

func parseTrailingYear(name string) int {
	name = strings.TrimSpace(name)
	if len(name) < 6 || name[len(name)-1] != ')' || name[len(name)-6] != '(' {
		return 0
	}
	y := 0
	for _, ch := range name[len(name)-5 : len(name)-1] {
		if ch < '0' || ch > '9' {
			return 0
		}
		y = y*10 + int(ch-'0')
	}
	if y >= 1900 && y <= 2100 {
		return y
	}
	return 0
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// RememberAiring stores an airing and returns its stable short reference ID.
func (c *Cache) RememberAiring(a Airing) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rememberAiringLocked(a, c.now())
}

// LookupAiring retrieves a previously cached airing by its reference ID.
func (c *Cache) LookupAiring(ref string) (Airing, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	ent, ok := c.airingRefs[ref]
	if !ok {
		return Airing{}, false
	}
	return ent.airing, true
}

// AiringRef computes a stable short ID for an airing without mutating the cache.
func AiringRef(a Airing) string {
	raw := fmt.Sprintf("%s|%s|%d|%s", a.Source, a.Channel, a.Time, a.ProgramID)
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:8])
}

func (c *Cache) rememberAiringLocked(a Airing, now time.Time) string {
	ref := AiringRef(a)
	if len(c.airingRefs) >= maxAiringRefs {
		c.evictOldestAiringLocked()
	}
	c.airingRefs[ref] = airingRefEntry{airing: a, seenAt: now}
	return ref
}

func (c *Cache) evictSearchesLocked(now time.Time) {
	var oldestKey string
	var oldestExp time.Time
	for k, v := range c.searches {
		if now.After(v.expires) {
			delete(c.searches, k)
			continue
		}
		if oldestKey == "" || v.expires.Before(oldestExp) {
			oldestKey = k
			oldestExp = v.expires
		}
	}
	if len(c.searches) >= maxSearchEntries && oldestKey != "" {
		delete(c.searches, oldestKey)
	}
}

func (c *Cache) evictOldestAiringLocked() {
	var oldestKey string
	var oldestSeen time.Time
	for k, v := range c.airingRefs {
		if oldestKey == "" || v.seenAt.Before(oldestSeen) {
			oldestKey = k
			oldestSeen = v.seenAt
		}
	}
	if oldestKey != "" {
		delete(c.airingRefs, oldestKey)
	}
}
