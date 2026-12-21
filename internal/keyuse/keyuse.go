// Package keyuse records when this program last used an API key, because
// OKX does not report it. OKX deletes a key with Trade permission and no IP
// allowlist after 14 days without use; the record gives an estimate only.
package keyuse

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"okx-mcp/internal/okx"
)

const (
	// Window is the inactivity period after which OKX deletes such a key.
	Window = 14 * 24 * time.Hour
	// Soon is how long before the estimated expiry the warning starts.
	Soon = 3 * 24 * time.Hour
	// SoonEvent names the warning for clients and scripts.
	SoonEvent = "key-expiry-soon"
	// ExpiredEvent means the estimate has passed: check the key on OKX.
	ExpiredEvent = "key-expired-estimate"

	basis     = "local record of successful signed requests from okx-mcp on this machine; other programs using the key are not counted"
	throttle  = time.Minute
	maxRecord = 256
)

// Record is stored as JSON in a 0600 file named after a hash of the key.
type Record struct {
	LastPrivateMS int64 `json:"last_private_call_ms"`
	LastOrderMS   int64 `json:"last_order_call_ms,omitempty"`
}

// Store holds the record of one key in one environment.
type Store struct {
	path    string
	mu      sync.Mutex
	written time.Time
	pending Record
}

// Open names the record without storing the key. root is the configuration
// directory; nothing is created until the first Touch.
func Open(root string, demo bool, apiKey string) *Store {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%t/%s", demo, apiKey)))
	return &Store{path: filepath.Join(root, "keys", fmt.Sprintf("%x.json", sum))}
}

// Load returns the stored record, if any.
func (s *Store) Load() (Record, bool) {
	data, err := os.ReadFile(s.path)
	var r Record
	if err != nil || len(data) > maxRecord || json.Unmarshal(data, &r) != nil || r.LastPrivateMS <= 0 {
		return Record{}, false
	}
	return r, true
}

// Touch records a successful signed request. Reads are written at most once
// a minute; failures are ignored because the record is advisory.
func (s *Store) Touch(at time.Time, order bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms := at.UnixMilli()
	s.pending.LastPrivateMS = max(s.pending.LastPrivateMS, ms)
	if order {
		s.pending.LastOrderMS = max(s.pending.LastOrderMS, ms)
	}
	if !order && at.Sub(s.written) < throttle {
		return
	}
	r := s.pending
	if old, ok := s.Load(); ok {
		r.LastPrivateMS = max(r.LastPrivateMS, old.LastPrivateMS)
		r.LastOrderMS = max(r.LastOrderMS, old.LastOrderMS)
	}
	if write(s.path, r) == nil {
		s.written = at
	}
}

func write(path string, r Record) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".key-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Assess estimates the expiry of a key with Trade permission and no IP
// allowlist from a record read before the current request.
func Assess(r Record, found bool, perms okx.KeyPermissions, now time.Time) *okx.KeyActivity {
	a := &okx.KeyActivity{Basis: basis}
	if found {
		last := time.UnixMilli(r.LastPrivateMS).UTC()
		a.LastPrivateCall = &last
	}
	if !perms.Trade || perms.IPRestricted {
		a.Note = "OKX does not expire this key for inactivity"
		return a
	}
	if !found {
		a.Note = "no recorded use yet; OKX deletes this key after 14 days without use"
		return a
	}
	expiry := a.LastPrivateCall.Add(Window)
	a.EstimatedExpiry = &expiry
	switch {
	case !now.Before(expiry):
		a.Event = ExpiredEvent
	case expiry.Sub(now) <= Soon:
		a.Event = SoonEvent
	}
	return a
}
