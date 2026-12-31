package app

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"sync"
	"time"
)

const (
	nonceTTL     = 2 * time.Hour
	maxNonceSize = 512
)

type nonceEntry struct {
	viewerID int64
	expires  time.Time
}

type nonceStore struct {
	mu      sync.Mutex
	entries map[string]nonceEntry
	now     func() time.Time
}

func newNonceStore() *nonceStore {
	return &nonceStore{
		entries: make(map[string]nonceEntry),
		now:     time.Now,
	}
}

func (s *nonceStore) issue(viewerID int64) string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return ""
	}
	tok := hex.EncodeToString(raw[:])
	now := s.now()

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) >= maxNonceSize {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range s.entries {
			if now.After(v.expires) {
				delete(s.entries, k)
				continue
			}
			if oldestKey == "" || v.expires.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expires
			}
		}
		if len(s.entries) >= maxNonceSize && oldestKey != "" {
			delete(s.entries, oldestKey)
		}
	}
	s.entries[tok] = nonceEntry{viewerID: viewerID, expires: now.Add(nonceTTL)}
	return tok
}

func (s *nonceStore) valid(tok string, viewerID int64) bool {
	if len(tok) != 32 || viewerID <= 0 {
		return false
	}
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, v := range s.entries {
		if now.After(v.expires) {
			delete(s.entries, k)
			continue
		}
		if subtle.ConstantTimeCompare([]byte(k), []byte(tok)) == 1 {
			return v.viewerID == viewerID
		}
	}
	return false
}
