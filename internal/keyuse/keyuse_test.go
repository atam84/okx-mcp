package keyuse

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func TestTouchAndAssess(t *testing.T) {
	root := t.TempDir()
	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	s := Open(root, false, "key-sentinel-1234")
	if _, ok := s.Load(); ok {
		t.Fatal("record before use")
	}
	s.Touch(now, false)
	s.Touch(now.Add(30*time.Second), false) // throttled
	r, ok := s.Load()
	if !ok || r.LastPrivateMS != now.UnixMilli() || r.LastOrderMS != 0 {
		t.Fatal(r, ok)
	}
	s.Touch(now.Add(40*time.Second), true) // orders are never throttled
	if r, _ = s.Load(); r.LastPrivateMS != now.Add(40*time.Second).UnixMilli() || r.LastOrderMS != r.LastPrivateMS {
		t.Fatal(r)
	}
	// Another process with an older clock never moves the record back.
	Open(root, false, "key-sentinel-1234").Touch(now.Add(-time.Hour), false)
	if r2, _ := s.Load(); r2 != r {
		t.Fatal(r2)
	}
	files, err := filepath.Glob(filepath.Join(root, "keys", "*.json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	data, _ := os.ReadFile(files[0])
	if info, _ := os.Stat(files[0]); info.Mode().Perm() != 0600 || strings.Contains(string(data)+files[0], "sentinel") {
		t.Fatal("record mode or key leak", files[0])
	}
	if Open(root, true, "key-sentinel-1234").path == s.path || Open(root, false, "other").path == s.path {
		t.Fatal("records not separated by environment and key")
	}

	trade := okx.KeyPermissions{Trade: true}
	last := Record{LastPrivateMS: now.UnixMilli()}
	for _, c := range []struct {
		perms okx.KeyPermissions
		found bool
		at    time.Time
		event string
		dated bool
	}{
		{trade, true, now.Add(10 * 24 * time.Hour), "", true},
		{trade, true, now.Add(11*24*time.Hour + time.Second), SoonEvent, true},
		{trade, true, now.Add(Window), ExpiredEvent, true},
		{trade, false, now, "", false},
		{okx.KeyPermissions{Trade: true, IPRestricted: true}, true, now.Add(20 * 24 * time.Hour), "", false},
		{okx.KeyPermissions{Read: true}, true, now.Add(20 * 24 * time.Hour), "", false},
	} {
		a := Assess(last, c.found, c.perms, c.at)
		if a.Event != c.event || (a.EstimatedExpiry != nil) != c.dated || a.Basis == "" || c.found != (a.LastPrivateCall != nil) {
			t.Fatalf("%+v: %+v", c, a)
		}
		if c.dated && !a.EstimatedExpiry.Equal(now.Add(Window)) {
			t.Fatal(a.EstimatedExpiry)
		}
	}
}
