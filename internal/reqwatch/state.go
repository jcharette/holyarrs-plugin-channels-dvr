package reqwatch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const (
	stateFileName  = "requests.json"
	maxDismissed   = 512
	maxSuppressed  = 512
	maxTrackedJobs = 512
)

// TrackedRequestJob records metadata about a Channels DVR job scheduled for a HolyArrs request.
type TrackedRequestJob struct {
	JobID       string `json:"job_id"`
	AskID       int64  `json:"ask_id"`
	ItemKey     string `json:"item_key"`
	AiringRef   string `json:"airing_ref"`
	Season      int    `json:"season,omitempty"`
	Episode     int    `json:"episode,omitempty"`
	Auto        bool   `json:"auto,omitempty"`
	ScheduledAt int64  `json:"scheduled_at"`
}

type stateData struct {
	Dismissed      map[int64]int64              `json:"dismissed"`
	SuppressedKeys map[string]int64             `json:"suppressed_keys"`
	TrackedJobs    map[string]TrackedRequestJob `json:"tracked_jobs"`
}

type stateStore struct {
	mu   sync.RWMutex
	path string
	data stateData
}

func newStateStore(dataDir string) *stateStore {
	s := &stateStore{
		data: stateData{
			Dismissed:      make(map[int64]int64),
			SuppressedKeys: make(map[string]int64),
			TrackedJobs:    make(map[string]TrackedRequestJob),
		},
	}
	if dataDir != "" {
		s.path = filepath.Join(dataDir, stateFileName)
		if b, err := os.ReadFile(s.path); err == nil {
			var loaded stateData
			if json.Unmarshal(b, &loaded) == nil {
				if loaded.Dismissed != nil {
					s.data.Dismissed = loaded.Dismissed
				}
				if loaded.SuppressedKeys != nil {
					s.data.SuppressedKeys = loaded.SuppressedKeys
				}
				if loaded.TrackedJobs != nil {
					s.data.TrackedJobs = loaded.TrackedJobs
				}
			}
		}
	}
	return s
}

func (s *stateStore) isDismissed(askID int64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.data.Dismissed[askID]
	return ok
}

func (s *stateStore) dismiss(askID int64, now int64) {
	if askID <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.Dismissed) >= maxDismissed {
		evictOldestInt64(s.data.Dismissed)
	}
	s.data.Dismissed[askID] = now
	s.saveLocked()
}

func (s *stateStore) isSuppressed(itemKey string) bool {
	if itemKey == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.data.SuppressedKeys[itemKey]
	return ok
}

func (s *stateStore) noteJobCancelled(jobID string, now int64) (string, bool) {
	if jobID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tj, ok := s.data.TrackedJobs[jobID]
	if !ok {
		return "", false
	}
	delete(s.data.TrackedJobs, jobID)
	if tj.ItemKey != "" {
		if len(s.data.SuppressedKeys) >= maxSuppressed {
			evictOldestString(s.data.SuppressedKeys)
		}
		s.data.SuppressedKeys[tj.ItemKey] = now
	}
	s.saveLocked()
	return tj.ItemKey, tj.Auto
}

func (s *stateStore) isAutoJob(jobID string) bool {
	if jobID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	tj, ok := s.data.TrackedJobs[jobID]
	return ok && tj.Auto
}

func (s *stateStore) trackJob(tj TrackedRequestJob) {
	if tj.JobID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.TrackedJobs) >= maxTrackedJobs {
		evictOldestJob(s.data.TrackedJobs)
	}
	s.data.TrackedJobs[tj.JobID] = tj
	s.saveLocked()
}

func (s *stateStore) trackedJobs() map[string]TrackedRequestJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[string]TrackedRequestJob, len(s.data.TrackedJobs))
	for k, v := range s.data.TrackedJobs {
		cp[k] = v
	}
	return cp
}

func (s *stateStore) saveLocked() {
	if s.path == "" {
		return
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.path)
}

func evictOldestInt64(m map[int64]int64) {
	var oldestKey int64
	var oldest int64
	first := true
	for k, v := range m {
		if first || v < oldest {
			oldestKey = k
			oldest = v
			first = false
		}
	}
	if !first {
		delete(m, oldestKey)
	}
}

func evictOldestString(m map[string]int64) {
	var oldestKey string
	var oldest int64
	first := true
	for k, v := range m {
		if first || v < oldest {
			oldestKey = k
			oldest = v
			first = false
		}
	}
	if !first {
		delete(m, oldestKey)
	}
}

func evictOldestJob(m map[string]TrackedRequestJob) {
	var oldestKey string
	var oldest int64
	first := true
	for k, v := range m {
		if first || v.ScheduledAt < oldest {
			oldestKey = k
			oldest = v.ScheduledAt
			first = false
		}
	}
	if !first {
		delete(m, oldestKey)
	}
}
