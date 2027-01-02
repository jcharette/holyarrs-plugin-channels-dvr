package scanner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	stateFileName  = "scanner.json"
	maxDismissed   = 1024
	maxTrackedJobs = 512
)

// TrackedJob records metadata about a Channels DVR job scheduled via the scanner.
type TrackedJob struct {
	JobID          string    `json:"job_id"`
	OpportunityKey string    `json:"opportunity_key"`
	AiringRef      string    `json:"airing_ref"`
	TitleID        int64     `json:"title_id"`
	SlotID         int64     `json:"slot_id,omitempty"`
	Season         int       `json:"season,omitempty"`
	Episode        int       `json:"episode,omitempty"`
	IsUpgrade      bool      `json:"is_upgrade,omitempty"`
	Auto           bool      `json:"auto,omitempty"`
	ScheduledAt    time.Time `json:"scheduled_at"`
}

type persistedState struct {
	Dismissed   map[string]time.Time  `json:"dismissed"`
	TrackedJobs map[string]TrackedJob `json:"tracked_jobs"`
}

type stateStore struct {
	mu   sync.RWMutex
	path string
	data persistedState
}

func newStateStore(dataDir string) *stateStore {
	s := &stateStore{
		data: persistedState{
			Dismissed:   make(map[string]time.Time),
			TrackedJobs: make(map[string]TrackedJob),
		},
	}
	if dataDir != "" {
		s.path = filepath.Join(dataDir, stateFileName)
		if b, err := os.ReadFile(s.path); err == nil {
			var loaded persistedState
			if json.Unmarshal(b, &loaded) == nil {
				if loaded.Dismissed != nil {
					s.data.Dismissed = loaded.Dismissed
				}
				if loaded.TrackedJobs != nil {
					s.data.TrackedJobs = loaded.TrackedJobs
				}
			}
		}
	}
	return s
}

func (s *stateStore) isDismissed(key string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.data.Dismissed[key]
	return ok
}

func (s *stateStore) dismiss(key string, now time.Time) {
	if key == "" {
		return
	}
	s.dismissMany([]string{key}, now)
}

func (s *stateStore) dismissMany(keys []string, now time.Time) {
	if len(keys) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, key := range keys {
		if key == "" {
			continue
		}
		if len(s.data.Dismissed) >= maxDismissed {
			evictOldestTime(s.data.Dismissed)
		}
		s.data.Dismissed[key] = now
		changed = true
	}
	if changed {
		s.saveLocked()
	}
}

func (s *stateStore) trackJob(j TrackedJob) {
	if j.JobID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.data.TrackedJobs) >= maxTrackedJobs {
		evictOldestJob(s.data.TrackedJobs)
	}
	s.data.TrackedJobs[j.JobID] = j
	s.saveLocked()
}

func (s *stateStore) isUpgradeJob(jobID string) bool {
	if jobID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	j, ok := s.data.TrackedJobs[jobID]
	return ok && j.IsUpgrade
}

func (s *stateStore) isAutoJob(jobID string) bool {
	if jobID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	j, ok := s.data.TrackedJobs[jobID]
	return ok && j.Auto
}

func (s *stateStore) trackedSnapshot() map[string]TrackedJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := make(map[string]TrackedJob, len(s.data.TrackedJobs))
	for k, v := range s.data.TrackedJobs {
		cp[k] = v
	}
	return cp
}

// noteJobCancelled removes jobID from TrackedJobs. If it was auto-scheduled,
// its opportunity key is dismissed so subsequent scans won't re-schedule it.
func (s *stateStore) noteJobCancelled(jobID string, now time.Time) (string, bool) {
	if jobID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.data.TrackedJobs[jobID]
	if !ok {
		return "", false
	}
	delete(s.data.TrackedJobs, jobID)
	if j.Auto && j.OpportunityKey != "" {
		if len(s.data.Dismissed) >= maxDismissed {
			evictOldestTime(s.data.Dismissed)
		}
		s.data.Dismissed[j.OpportunityKey] = now
	}
	s.saveLocked()
	return j.OpportunityKey, j.Auto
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

func evictOldestTime(m map[string]time.Time) {
	var oldestKey string
	var oldest time.Time
	for k, v := range m {
		if oldestKey == "" || v.Before(oldest) {
			oldestKey = k
			oldest = v
		}
	}
	if oldestKey != "" {
		delete(m, oldestKey)
	}
}

func evictOldestJob(m map[string]TrackedJob) {
	var oldestKey string
	var oldest time.Time
	for k, v := range m {
		if oldestKey == "" || v.ScheduledAt.Before(oldest) {
			oldestKey = k
			oldest = v.ScheduledAt
		}
	}
	if oldestKey != "" {
		delete(m, oldestKey)
	}
}
