package binance

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// Key types, as stored in credentials and shown to the user.
const (
	KeyTypeEd25519 = "ed25519"
	KeyTypeHMAC    = "hmac"
)

// Signer computes the `signature` parameter of a signed request. The payload
// is the percent-encoded query string (signed requests send no body).
type Signer interface {
	Sign(payload string) string
	KeyType() string
}

type hmacSigner struct{ secret string }

// NewHMACSigner signs with HMAC-SHA256 and returns a lowercase hex digest.
// Binance has deprecated HMAC keys in favour of Ed25519; this exists so
// existing keys keep working.
func NewHMACSigner(secret string) (Signer, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("HMAC secret is empty")
	}
	return &hmacSigner{secret: secret}, nil
}

func (s *hmacSigner) Sign(payload string) string { return hmacSignature(s.secret, payload) }
func (s *hmacSigner) KeyType() string            { return KeyTypeHMAC }

func hmacSignature(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

type ed25519Signer struct{ key ed25519.PrivateKey }

// NewEd25519Signer signs with an Ed25519 private key in PKCS#8 PEM form and
// returns a standard base64 signature. The private key never leaves this
// process; Binance only ever sees the matching public key.
func NewEd25519Signer(privatePEM []byte) (Signer, error) {
	key, err := ParseEd25519PrivateKey(privatePEM)
	if err != nil {
		return nil, err
	}
	return &ed25519Signer{key: key}, nil
}

func (s *ed25519Signer) Sign(payload string) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(s.key, []byte(payload)))
}

func (s *ed25519Signer) KeyType() string { return KeyTypeEd25519 }

// ParseEd25519PrivateKey accepts an unencrypted PKCS#8 "PRIVATE KEY" PEM
// block, which is what `openssl genpkey -algorithm ed25519` and
// GenerateEd25519Key produce. Errors never include key material.
func ParseEd25519PrivateKey(privatePEM []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(privatePEM)
	if block == nil {
		return nil, errors.New("Ed25519 private key is not PEM encoded")
	}
	if block.Type == "ENCRYPTED PRIVATE KEY" {
		return nil, errors.New("Ed25519 private key is passphrase-encrypted; export it unencrypted (PKCS#8) or let setup generate one")
	}
	if block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("expected a PEM %q block (PKCS#8), got %q", "PRIVATE KEY", block.Type)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("Ed25519 private key: invalid PKCS#8 data")
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("private key is not an Ed25519 key")
	}
	return key, nil
}

// GenerateEd25519Key returns a new private key as PKCS#8 PEM.
func GenerateEd25519Key() ([]byte, error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

// Ed25519PublicKeyPEM derives the "PUBLIC KEY" PEM block that the user
// registers on Binance as a self-generated API key.
func Ed25519PublicKeyPEM(privatePEM []byte) ([]byte, error) {
	key, err := ParseEd25519PrivateKey(privatePEM)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), nil
}
