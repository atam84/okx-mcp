// Package credentials loads the Binance API key from environment variables
// (used by MCP client config forms) or from the OS keychain (written by
// `ro-binance-mcp setup`), never from plain config files.
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"

	"github.com/zalando/go-keyring"

	"ro-binance-mcp/internal/binance"
)

const (
	EnvAPIKey         = "BINANCE_API_KEY"
	EnvAPISecret      = "BINANCE_API_SECRET"
	EnvPrivateKeyFile = "BINANCE_PRIVATE_KEY_FILE"

	keyringService = "ro-binance-mcp"
	keyringUser    = "default"
	maxKeyFileSize = 16 << 10
)

// ErrNotConfigured means neither the environment nor the keychain holds a key.
var ErrNotConfigured = errors.New("no Binance API key configured: run `ro-binance-mcp setup`, or set " +
	EnvAPIKey + " with " + EnvPrivateKeyFile + " (Ed25519) or " + EnvAPISecret + " (HMAC)")

type Credentials struct {
	Type          string `json:"type"`
	APIKey        string `json:"api_key"`
	Secret        string `json:"secret,omitempty"`
	PrivateKeyPEM string `json:"private_key_pem,omitempty"`
	// Source is "environment" or "keychain"; it is not stored.
	Source string `json:"-"`
}

// Load prefers the environment so a client's config form can override the
// keychain, and falls back to the keychain otherwise.
func Load() (Credentials, error) {
	c, found, err := fromEnv(os.Getenv)
	if err != nil || found {
		return c, err
	}
	return loadKeychain()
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
	key, secret, keyFile := envValue(getenv, EnvAPIKey), envValue(getenv, EnvAPISecret), envValue(getenv, EnvPrivateKeyFile)
	if key == "" && secret == "" && keyFile == "" {
		return Credentials{}, false, nil
	}
	c := Credentials{APIKey: key, Source: "environment"}
	switch {
	case key == "":
		return Credentials{}, true, fmt.Errorf("%s is not set", EnvAPIKey)
	case secret != "" && keyFile != "":
		return Credentials{}, true, fmt.Errorf("set only one of %s (Ed25519) or %s (HMAC)", EnvPrivateKeyFile, EnvAPISecret)
	case keyFile != "":
		pem, err := ReadPrivateKeyFile(keyFile)
		if err != nil {
			return Credentials{}, true, err
		}
		c.Type, c.PrivateKeyPEM = binance.KeyTypeEd25519, string(pem)
	case secret != "":
		c.Type, c.Secret = binance.KeyTypeHMAC, secret
	default:
		return Credentials{}, true, fmt.Errorf("%s is set; also set %s (Ed25519) or %s (HMAC)", EnvAPIKey, EnvPrivateKeyFile, EnvAPISecret)
	}
	return c, true, c.Validate()
}

// ReadPrivateKeyFile reads an Ed25519 PKCS#8 PEM file, refusing on Unix a file
// that other users can read.
func ReadPrivateKeyFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open private key file: %w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("private key path is not a regular file")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("private key file %s is accessible to other users; run chmod 600 on it", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxKeyFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxKeyFileSize {
		return nil, errors.New("private key file is too large")
	}
	if _, err := binance.ParseEd25519PrivateKey(data); err != nil {
		return nil, err
	}
	return data, nil
}

func (c Credentials) Validate() error {
	if c.APIKey == "" {
		return errors.New("API key is empty")
	}
	for _, r := range c.APIKey {
		if r < 0x21 || r > 0x7e {
			return errors.New("API key contains spaces or non-printable characters")
		}
	}
	switch c.Type {
	case binance.KeyTypeEd25519:
		_, err := binance.ParseEd25519PrivateKey([]byte(c.PrivateKeyPEM))
		return err
	case binance.KeyTypeHMAC:
		if strings.TrimSpace(c.Secret) == "" {
			return errors.New("HMAC secret is empty")
		}
		return nil
	default:
		return fmt.Errorf("unknown key type %q", c.Type)
	}
}

// Auth builds the signer for the binance client.
func (c Credentials) Auth() (*binance.Auth, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var signer binance.Signer
	var err error
	if c.Type == binance.KeyTypeEd25519 {
		signer, err = binance.NewEd25519Signer([]byte(c.PrivateKeyPEM))
	} else {
		signer, err = binance.NewHMACSigner(c.Secret)
	}
	if err != nil {
		return nil, err
	}
	return &binance.Auth{APIKey: c.APIKey, Signer: signer}, nil
}

// MaskedKey shows enough of the API key to recognise it on Binance's API
// Management page.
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

func loadKeychain() (Credentials, error) {
	blob, err := keyring.Get(keyringService, keyringUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return Credentials{}, ErrNotConfigured
	}
	if err != nil {
		return Credentials{}, keychainError(err)
	}
	var c Credentials
	if err := json.Unmarshal([]byte(blob), &c); err != nil {
		return Credentials{}, errors.New("OS keychain entry is corrupted; run `ro-binance-mcp setup` again")
	}
	c.Source = "keychain"
	return c, c.Validate()
}

// Save stores the credentials in the OS keychain, replacing any previous key.
func Save(c Credentials) error {
	if err := c.Validate(); err != nil {
		return err
	}
	blob, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := keyring.Set(keyringService, keyringUser, string(blob)); err != nil {
		return keychainError(err)
	}
	return nil
}

// Delete removes the stored key. It reports false if there was none.
func Delete() (bool, error) {
	err := keyring.Delete(keyringService, keyringUser)
	if errors.Is(err, keyring.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, keychainError(err)
	}
	return true, nil
}
