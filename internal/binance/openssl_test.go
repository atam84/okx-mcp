package binance

import (
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestEd25519MatchesOpenSSL checks key parsing and signatures against OpenSSL,
// the tool Binance's documentation uses. Ed25519 is deterministic, so both
// must produce the same bytes.
func TestEd25519MatchesOpenSSL(t *testing.T) {
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl not installed")
	}
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "key.pem")
	payloadPath := filepath.Join(dir, "payload")
	payload := "omitZeroBalances=true&recvWindow=5000&timestamp=1499827319559"
	if out, err := exec.Command(openssl, "genpkey", "-algorithm", "ed25519", "-out", keyPath).CombinedOutput(); err != nil {
		t.Skipf("openssl cannot generate ed25519 keys: %s", out)
	}
	if err := os.WriteFile(payloadPath, []byte(payload), 0600); err != nil {
		t.Fatal(err)
	}
	want, err := exec.Command(openssl, "pkeyutl", "-sign", "-rawin", "-inkey", keyPath, "-in", payloadPath).Output()
	if err != nil {
		t.Skipf("openssl pkeyutl -rawin unsupported: %v", err)
	}
	privatePEM, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewEd25519Signer(privatePEM)
	if err != nil {
		t.Fatalf("OpenSSL key rejected: %v", err)
	}
	if got := signer.Sign(payload); got != base64.StdEncoding.EncodeToString(want) {
		t.Fatalf("signature differs from OpenSSL:\n got %s\nwant %s", got, base64.StdEncoding.EncodeToString(want))
	}
}
