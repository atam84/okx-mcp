// Package credentials loads the OKX API key from environment variables (used
// by MCP client config forms) or from the OS keychain (written by
// `okx-mcp setup`), never from plain config files. Live and demo-trading keys
// are stored separately, because OKX issues them separately.
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/zalando/go-keyring"

	"okx-mcp/internal/okx"
)

const (
	EnvAPIKey     = "OKX_API_KEY"
	EnvAPISecret  = "OKX_API_SECRET"
	EnvPassphrase = "OKX_API_PASSPHRASE"

	keyringService = "okx-mcp"
)

// KeychainEntry describes the service and user without reading a credential.
func KeychainEntry(demo bool) string {
	return keyringService + "/" + keyringUser(demo)
}

func keyringUser(demo bool) string {
	if demo {
		return "demo"
	}
	return "live"
}

// NotConfigured is the error for a missing key, with the command that fixes it.
func NotConfigured(demo bool) error {
	setup := "okx-mcp setup"
	kind := "OKX API key"
	if demo {
		setup, kind = "okx-mcp setup -demo", "OKX demo-trading API key"
	}
	return fmt.Errorf("no %s configured: run `%s`, or set %s, %s and %s", kind, setup, EnvAPIKey, EnvAPISecret, EnvPassphrase)
}

// ErrNotConfigured matches the error of NotConfigured with errors.Is.
var ErrNotConfigured = errors.New("no OKX API key configured")

type notConfigured struct{ error }

func (notConfigured) Is(target error) bool { return target == ErrNotConfigured }

type Credentials struct {
	APIKey     string `json:"api_key"`
	Secret     string `json:"secret"`
	Passphrase string `json:"passphrase"`
	// Source is "environment" or "keychain"; it is not stored.
	Source string `json:"-"`
}

// Load prefers the environment so a client's config form can override the
// keychain, and falls back to the keychain entry for the mode otherwise.
func Load(demo bool) (Credentials, error) {
	c, found, err := fromEnv(os.Getenv)
	if err != nil || found {
		return c, err
	}
	return loadKeychain(demo)
}

// envValue treats unexpanded placeholders such as "${user_config.api_key}" as
// unset: some MCP clients pass them through literally for empty optional fields.
func envValue(getenv func(string) string, name string) string {
	v := strings.TrimSpace(getenv(name))
	if strings.HasPrefix(v, "${") && strings.HasSuffix(v, "}") {
		return ""
	}
	return v
}

func fromEnv(getenv func(string) string) (Credentials, bool, error) {
	c := Credentials{APIKey: envValue(getenv, EnvAPIKey), Secret: envValue(getenv, EnvAPISecret),
		Passphrase: envValue(getenv, EnvPassphrase), Source: "environment"}
	if c.APIKey == "" && c.Secret == "" && c.Passphrase == "" {
		return Credentials{}, false, nil
	}
	var missing []string
	for _, v := range [][2]string{{EnvAPIKey, c.APIKey}, {EnvAPISecret, c.Secret}, {EnvPassphrase, c.Passphrase}} {
		if v[1] == "" {
			missing = append(missing, v[0])
		}
	}
	if len(missing) > 0 {
		return Credentials{}, true, fmt.Errorf("set %s too: OKX keys need the API key, secret key and passphrase", strings.Join(missing, " and "))
	}
	return c, true, c.Validate()
}

func printable(name, value string) error {
	if value == "" {
		return fmt.Errorf("%s is empty", name)
	}
	for _, r := range value {
		if r < 0x21 || r > 0x7e {
			return fmt.Errorf("%s contains spaces or non-printable characters", name)
		}
	}
	return nil
}

func (c Credentials) Validate() error {
	if err := printable("API key", c.APIKey); err != nil {
		return err
	}
	if err := printable("secret key", c.Secret); err != nil {
		return err
	}
	return printable("passphrase", c.Passphrase)
}

// Auth returns what the okx client signs with.
func (c Credentials) Auth() (*okx.Auth, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return &okx.Auth{APIKey: c.APIKey, Secret: c.Secret, Passphrase: c.Passphrase}, nil
}

// MaskedKey shows enough of the API key to recognise it on OKX's API page.
func (c Credentials) MaskedKey() string {
	if len(c.APIKey) < 12 {
		return "****"
	}
	return c.APIKey[:4] + "…" + c.APIKey[len(c.APIKey)-4:]
}

func keychainError(err error) error {
	hint := ""
	if runtime.GOOS == "linux" {
		hint = " (Linux needs a Secret Service such as GNOME Keyring or KWallet; without one, use environment variables)"
	}
	return fmt.Errorf("OS keychain: %w%s", err, hint)
}

func loadKeychain(demo bool) (Credentials, error) {
	blob, err := keyring.Get(keyringService, keyringUser(demo))
	if errors.Is(err, keyring.ErrNotFound) {
		return Credentials{}, notConfigured{NotConfigured(demo)}
	}
	if err != nil {
		return Credentials{}, keychainError(err)
	}
	var c Credentials
	if err := json.Unmarshal([]byte(blob), &c); err != nil {
		return Credentials{}, errors.New("OS keychain entry is corrupted; run `okx-mcp setup` again")
	}
	c.Source = "keychain"
	return c, c.Validate()
}

// Save stores the credentials in the OS keychain, replacing any previous key
// for the same mode.
func Save(demo bool, c Credentials) error {
	if err := c.Validate(); err != nil {
		return err
	}
	blob, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := keyring.Set(keyringService, keyringUser(demo), string(blob)); err != nil {
		return keychainError(err)
	}
	return nil
}

// Delete removes the stored key of one mode. It reports false if there was none.
func Delete(demo bool) (bool, error) {
	err := keyring.Delete(keyringService, keyringUser(demo))
	if errors.Is(err, keyring.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, keychainError(err)
	}
	return true, nil
}
