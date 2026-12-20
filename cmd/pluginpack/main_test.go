package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"okx-mcp/internal/pluginmanager"
)

func TestPackage(t *testing.T) {
	src := t.TempDir()
	dir := filepath.Join(src, "demo")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := runtime.GOOS + "/" + runtime.GOARCH
	bin := filepath.Join(dir, "plugin")
	build := exec.Command("go", "build", "-o", bin, "../../internal/pluginmanager/testdata/probe.go")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	s := map[string]any{"type": "object"}
	m := pluginmanager.Manifest{ID: "demo", Language: "Go", Version: "1.0.0", Name: "Demo", Description: "Demo", CoreMin: "1.0.0-beta", CoreMax: "2.0.0", Protocol: "1.0", InputSchema: s, OutputSchema: s, Permissions: []string{}, Example: map[string]any{}, Executable: "plugin", Platform: target, SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	b, _ := json.Marshal(m)
	for f, content := range map[string]string{"manifest.json": string(b), "README.md": "sample", "README.fr.md": "exemple", "SKILL.md": "sample", "VERSION": m.Version, "LICENSE": "MIT notice", "THIRD_PARTY_NOTICES.md": "original terms", "private.txt": "ignore"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name string) error {
		return pack(src, "demo", m.Version, "1.0.0-beta", target, filepath.Join(src, name))
	}
	if err := write("a.zip"); err != nil {
		t.Fatal(err)
	}
	if err := write("a.zip"); err == nil {
		t.Fatal("overwrote archive")
	}
	if err := write("b.zip"); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(src, "a.zip"))
	second, _ := os.ReadFile(filepath.Join(src, "b.zip"))
	if !bytes.Equal(first, second) {
		t.Fatal("ZIP not reproducible")
	}
	z, err := zip.NewReader(bytes.NewReader(first), int64(len(first)))
	if err != nil || len(z.File) != 8 {
		t.Fatal(err)
	}
	if z.File[1].Name != "demo/plugin" || z.File[1].Mode().Perm() != 0755 {
		t.Fatal(z.File[1])
	}
	if doc, err := fs.ReadFile(z, "demo/README.fr.md"); err != nil || string(doc) != "exemple" {
		t.Fatal("missing French guide", err)
	}
	if doc, err := fs.ReadFile(z, "demo/LICENSE"); err != nil || string(doc) != "MIT notice" {
		t.Fatal("missing license", err)
	}
	if doc, err := fs.ReadFile(z, "demo/THIRD_PARTY_NOTICES.md"); err != nil || string(doc) != "original terms" {
		t.Fatal("missing third-party notice", err)
	}
	for _, name := range []string{"LICENSE", "THIRD_PARTY_NOTICES.md", "README.fr.md"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := write("english-only.zip"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("tampered"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := write("bad.zip"); err == nil {
		t.Fatal("corrupt package accepted")
	}
}
