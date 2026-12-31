package dvrsource

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
)

const (
	downloadsFileName = "downloads.json"
	maxTrackedItems   = 512
)

// Tracked records a download grabbed by HolyArrs via the native channels-dvr Indexer/Downloader.
type Tracked struct {
	ID       string          `json:"id"`
	JobID    string          `json:"job_id"`
	Name     string          `json:"name"`
	Category string          `json:"category"`
	Airing   channels.Airing `json:"airing"`
	FileID   string          `json:"file_id,omitempty"`
	AddedAt  int64           `json:"added_at"`
	State    string          `json:"state,omitempty"`
	Error    string          `json:"error,omitempty"`
}

type store struct {
	mu    sync.RWMutex
	path  string
	items map[string]Tracked
}

func newStore(dataDir string) *store {
	s := &store{items: make(map[string]Tracked)}
	if dataDir != "" {
		s.path = filepath.Join(dataDir, downloadsFileName)
		if b, err := os.ReadFile(s.path); err == nil {
			var m map[string]Tracked
			if json.Unmarshal(b, &m) == nil && m != nil {
				s.items = m
			}
		}
	}
	return s
}

func (s *store) put(t Tracked) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.items) >= maxTrackedItems {
		var oldestID string
		var oldestAt int64
		for k, v := range s.items {
			if oldestID == "" || v.AddedAt < oldestAt {
				oldestID = k
				oldestAt = v.AddedAt
			}
		}
		if oldestID != "" {
			delete(s.items, oldestID)
		}
	}
	if t.AddedAt == 0 {
		t.AddedAt = time.Now().Unix()
	}
	s.items[t.ID] = t
	s.saveLocked()
}

func (s *store) get(id string) (Tracked, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.items[id]
	return v, ok
}

func (s *store) delete(id string) (Tracked, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.items[id]
	if ok {
		delete(s.items, id)
		s.saveLocked()
	}
	return v, ok
}

func (s *store) list(category string) []Tracked {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Tracked, 0, len(s.items))
	for _, v := range s.items {
		if category != "" && v.Category != category {
			continue
		}
		out = append(out, v)
	}
	return out
}

func (s *store) saveLocked() {
	if s.path == "" {
		return
	}
	b, err := json.MarshalIndent(s.items, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.path)
}
