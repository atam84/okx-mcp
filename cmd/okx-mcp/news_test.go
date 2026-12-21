package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewsCLI(t *testing.T) {
	db := filepath.Join(t.TempDir(), "local.db")
	t.Setenv("OKX_NEWS_DB", db)
	code, out := cliOutput(t, "news", "sources")
	if code != 0 || !json.Valid([]byte(out)) || !strings.Contains(out, "okx") {
		t.Fatal(code, out)
	}
	for _, action := range []string{"latest", "search", "portfolio", "unknown"} {
		if code, _ := cliOutput(t, "news", action); code == 0 {
			t.Fatal(action)
		}
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
