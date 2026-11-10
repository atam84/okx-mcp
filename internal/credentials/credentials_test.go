package credentials

import (
	"errors"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

const testKey = "37c541a1-0000-4c2b-8f8a-10fe7a038418"

func env(values map[string]string) func(string) string {
	return func(name string) string { return values[name] }
}

func TestFromEnv(t *testing.T) {
	full := map[string]string{EnvAPIKey: testKey, EnvAPISecret: "22582BD0CFF14C41EDBF1AB98506286D", EnvPassphrase: "Pass-phrase1"}
	with := func(changes map[string]string) map[string]string {
		out := map[string]string{}
		for k, v := range full {
			out[k] = v
		}
		for k, v := range changes {
			out[k] = v
		}
		return out
	}
	cases := []struct {
		name    string
		env     map[string]string
		found   bool
		wantErr string
	}{
		{name: "nothing set", env: map[string]string{}, found: false},
		{name: "unexpanded placeholders are unset", env: map[string]string{EnvAPIKey: "${user_config.api_key}",
			EnvAPISecret: "${user_config.api_secret}", EnvPassphrase: "${user_config.passphrase}"}, found: false},
		{name: "complete", env: full, found: true},
		{name: "no passphrase", env: with(map[string]string{EnvPassphrase: ""}), found: true, wantErr: EnvPassphrase},
		{name: "key only", env: map[string]string{EnvAPIKey: testKey}, found: true, wantErr: EnvAPISecret + " and " + EnvPassphrase},
		{name: "key with space", env: with(map[string]string{EnvAPIKey: "abc def"}), found: true, wantErr: "spaces"},
		{name: "control character in passphrase", env: with(map[string]string{EnvPassphrase: "a\x01b"}), found: true, wantErr: "non-printable"},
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
			if found {
				auth, err := c.Auth()
				if err != nil || auth.Passphrase != "Pass-phrase1" || c.Source != "environment" {
					t.Fatalf("auth %+v %v", auth, err)
				}
			}
		})
	}
}

func TestKeychainKeepsLiveAndDemoApart(t *testing.T) {
	keyring.MockInit()
	if _, err := loadKeychain(false); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "okx-mcp setup") {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
	if _, err := loadKeychain(true); !errors.Is(err, ErrNotConfigured) || !strings.Contains(err.Error(), "setup -demo") {
		t.Fatalf("expected the demo setup hint, got %v", err)
	}
	live := Credentials{APIKey: testKey, Secret: "live-secret", Passphrase: "live-pass"}
	if err := Save(false, live); err != nil {
		t.Fatal(err)
	}
	if _, err := loadKeychain(true); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("live key used for demo trading: %v", err)
	}
	got, err := loadKeychain(false)
	if err != nil {
		t.Fatal(err)
	}
	if got.Secret != live.Secret || got.Passphrase != live.Passphrase || got.Source != "keychain" {
		t.Fatalf("round trip mismatch: %+v", got)
	}
	if got.MaskedKey() != "37c5…8418" {
		t.Fatalf("mask %q", got.MaskedKey())
	}
	if deleted, err := Delete(false); err != nil || !deleted {
		t.Fatalf("delete: %v %v", deleted, err)
	}
	if deleted, err := Delete(false); err != nil || deleted {
		t.Fatalf("second delete: %v %v", deleted, err)
	}
	if err := Save(false, Credentials{APIKey: testKey, Secret: "s"}); err == nil {
		t.Fatal("credentials without a passphrase saved")
	}
}
