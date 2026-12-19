package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMobileRequiresExplicitConfiguration(t *testing.T) {
	if err := runMobile(nil); err == nil {
		t.Fatal("missing configuration")
	}
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("test\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if token, err := mobileSecret(path); token != "test" || err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := mobileSecret(path); err == nil {
		t.Fatal("public file accepted")
	}
}
