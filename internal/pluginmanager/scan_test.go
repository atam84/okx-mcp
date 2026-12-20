package pluginmanager

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func fixture(t *testing.T, dir, folder, id string, change func(*Manifest)) string {
	t.Helper()
	path := filepath.Join(dir, folder)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	m := sample()
	m.ID = id
	m.Platform = runtime.GOOS + "/" + runtime.GOARCH
	payload := []byte("#!/bin/sh\nexit 42\n")
	m.SHA256 = fmt.Sprintf("%x", sha256.Sum256(payload))
	if change != nil {
		change(&m)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, "manifest.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(path, "plugin"), payload, 0700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScan(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "absent")
	if c, err := Scan(missing, "1.0.0-beta"); err != nil || len(c.Plugins) != 0 {
		t.Fatal(c, err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := Scan("relative", "1.0.0"); err == nil {
		t.Fatal("relative path accepted")
	}
	scan := func() []Entry {
		t.Helper()
		c, err := Scan(dir, "1.0.0-beta")
		if err != nil {
			t.Fatal(err)
		}
		return c.Plugins
	}
	path := fixture(t, dir, "a", "zulu", func(m *Manifest) { m.Language = "Python" })
	if p := scan(); len(p) != 1 || p[0].Language != "Python" || p[0].Status != "Disabled" || p[0].Compatibility != "Compatible" {
		t.Fatal(p)
	}
	fixture(t, dir, "b", "alpha", func(m *Manifest) { m.CoreMin = "1.0.0" })
	if p := scan(); len(p) != 2 || p[0].ID != "alpha" || p[0].Compatibility != "Incompatible" || p[0].Reason == "" {
		t.Fatal(p)
	}
	fixture(t, dir, "c", "alpha", nil)
	if err := os.WriteFile(filepath.Join(path, "plugin"), []byte("tampered"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "broken"), 0700); err != nil {
		t.Fatal(err)
	}
	p := scan()
	if len(p) != 4 || p[0].Compatibility != "Unknown" || p[1].Reason != "duplicate plugin id" || p[2].Reason != p[1].Reason || p[3].Reason != "executable checksum mismatch" {
		t.Fatal(p)
	}
	for _, entry := range p {
		if entry.Status != "Invalid" {
			t.Fatal(entry)
		}
	}
}

func TestScanLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink permissions")
	}
	dir := t.TempDir()
	external := fixture(t, t.TempDir(), "target", "external", nil)
	if err := os.Symlink(external, filepath.Join(dir, "linked-dir")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"plugin", "manifest.json"} {
		path := fixture(t, dir, name, "linked", nil)
		file := filepath.Join(path, name)
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(external, name), file); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Scan(dir, "1.0.0")
	if err != nil || len(c.Plugins) != 2 || c.Plugins[0].Status != "Invalid" || c.Plugins[1].Status != "Invalid" {
		t.Fatal(c, err)
	}
}
