package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBooksInvalidReplay(t *testing.T) {
	file := filepath.Join(t.TempDir(), "invalid.jsonl")
	if err := os.WriteFile(file, []byte("invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runBooks([]string{"-instrument", "BTC-USDT", "-replay", file}); err == nil {
		t.Fatal("invalid replay reported success")
	}
}
