package importer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	StatusWaitingComskip  = "waiting_comskip"
	StatusReady           = "ready"
	StatusNeedsMatch      = "needs_match"
	StatusImported        = "imported"
	StatusSkippedExisting = "skipped_existing"
	StatusSkippedSports   = "skipped_sports"
	StatusCorrupted       = "corrupted"
	StatusDismissed       = "dismissed"
	StatusFailed          = "failed"

	stateFileName   = "imports.json"
	maxStateEntries = 8192
)

// Record tracks the import lifecycle of a single Channels DVR recorded file.
type Record struct {
	FileID           string    `json:"file_id"`
	Status           string    `json:"status"`
	TitleID          int64     `json:"title_id,omitempty"`
	TitleName        string    `json:"title_name,omitempty"`
	TitleKind        string    `json:"title_kind,omitempty"`
	Season           int       `json:"season,omitempty"`
	Episode          int       `json:"episode,omitempty"`
	SlotID           int64     `json:"slot_id,omitempty"`
	Target           string    `json:"target,omitempty"`
	Error            string    `json:"error,omitempty"`
	Fingerprint      string    `json:"fingerprint,omitempty"`
	CheckedAt        time.Time `json:"checked_at,omitempty"`
	FirstCompletedAt time.Time `json:"first_completed_at,omitempty"`
	ImportedAt       time.Time `json:"imported_at,omitempty"`
	CleanedUpAt      time.Time `json:"cleaned_up_at,omitempty"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type stateStore struct {
	mu      sync.RWMutex
	path    string
	dirty   bool
	records map[string]Record
}

func newStateStore(dataDir string) *stateStore {
	s := &stateStore{records: make(map[string]Record)}
	if dataDir != "" {
		s.path = filepath.Join(dataDir, stateFileName)
		if b, err := os.ReadFile(s.path); err == nil {
			var loaded map[string]Record
			if json.Unmarshal(b, &loaded) == nil && loaded != nil {
				s.records = loaded
			}
		}
	}
	return s
}

func (s *stateStore) get(fileID string) (Record, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.records[fileID]
	return r, ok
}

func (s *stateStore) put(r Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putLocked(r)
	s.dirty = false
	s.saveLocked()
}

func (s *stateStore) putDeferred(r Record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.putLocked(r)
	s.dirty = true
}

func (s *stateStore) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return
	}
	s.dirty = false
	s.saveLocked()
}

func (s *stateStore) putLocked(r Record) {
	if _, exists := s.records[r.FileID]; !exists && len(s.records) >= maxStateEntries {
		var oldestID string
		var oldestTime time.Time
		for k, v := range s.records {
			if oldestID == "" || v.UpdatedAt.Before(oldestTime) {
				oldestID = k
				oldestTime = v.UpdatedAt
			}
		}
		if oldestID != "" {
			delete(s.records, oldestID)
		}
	}
	s.records[r.FileID] = r
}

func (s *stateStore) saveLocked() {
	if s.path == "" {
		return
	}
	b, err := json.MarshalIndent(s.records, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.path)
}
