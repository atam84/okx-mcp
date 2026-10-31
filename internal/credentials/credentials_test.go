package credentials

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"ro-binance-mcp/internal/binance"
)

const testKey = "vmPUZE6mv9SD5VNHk4HlWFsOr6aKE2zvsw0MuIgwCIPy6utIco14y7Ju91duEh8A"

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func writeKey(t *testing.T, mode os.FileMode) string {
	t.Helper()
	pem, err := binance.GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(path, pem, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFromEnv(t *testing.T) {
	keyFile := writeKey(t, 0600)
	cases := []struct {
		name     string
		env      map[string]string
		found    bool
		wantType string
		wantErr  string
	}{
		{name: "nothing set", env: map[string]string{}, found: false},
		{name: "unexpanded placeholders are unset", env: map[string]string{EnvAPIKey: "${user_config.api_key}", EnvAPISecret: "${user_config.api_secret}"}, found: false},
		{name: "hmac", env: map[string]string{EnvAPIKey: testKey, EnvAPISecret: "s3cret"}, found: true, wantType: binance.KeyTypeHMAC},
		{name: "ed25519", env: map[string]string{EnvAPIKey: testKey, EnvPrivateKeyFile: keyFile}, found: true, wantType: binance.KeyTypeEd25519},
		{name: "both kinds", env: map[string]string{EnvAPIKey: testKey, EnvAPISecret: "s", EnvPrivateKeyFile: keyFile}, found: true, wantErr: "only one"},
		{name: "key only", env: map[string]string{EnvAPIKey: testKey}, found: true, wantErr: "also set"},
		{name: "secret only", env: map[string]string{EnvAPISecret: "s"}, found: true, wantErr: EnvAPIKey},
		{name: "key with space", env: map[string]string{EnvAPIKey: "abc def", EnvAPISecret: "s"}, found: true, wantErr: "spaces"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, found, err := fromEnv(env(tc.env))
			if found != tc.found {
				t.Fatalf("found = %v", found)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.Type != tc.wantType {
				t.Fatalf("type %q", c.Type)
			}
			if found {
				if _, err := c.Auth(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestPrivateKeyFileMustBePrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions only")
	}
	if _, err := ReadPrivateKeyFile(writeKey(t, 0644)); err == nil || !strings.Contains(err.Error(), "chmod 600") {
		t.Fatalf("world-readable key accepted: %v", err)
	}
}

func TestKeychainRoundTrip(t *testing.T) {
	keyring.MockInit()
	if _, err := loadKeychain(); err != ErrNotConfigured {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	pem, _ := binance.GenerateEd25519Key()
	want := Credentials{Type: binance.KeyTypeEd25519, APIKey: testKey, PrivateKeyPEM: string(pem)}
	if err := Save(want); err != nil {
		t.Fatal(err)
	}
	got, err := loadKeychain()
	if err != nil {
		t.Fatal(err)
	}
	if got.APIKey != want.APIKey || got.PrivateKeyPEM != want.PrivateKeyPEM || got.Source != "keychain" {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if got.MaskedKey() != "vmPU…Eh8A" {
		t.Fatalf("mask %q", got.MaskedKey())
	}
	if deleted, err := Delete(); err != nil || !deleted {
		t.Fatalf("delete: %v %v", deleted, err)
	}
	if deleted, err := Delete(); err != nil || deleted {
		t.Fatalf("second delete: %v %v", deleted, err)
	}
	if err := Save(Credentials{Type: binance.KeyTypeHMAC, APIKey: testKey}); err == nil {
		t.Fatal("invalid credentials saved")
	}
}
