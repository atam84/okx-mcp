package dashboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

func TestAccountHTML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.html")
	r := Report{Account: Account{Portfolio: portfolio.Portfolio{GeneratedAt: time.Now(), QuoteCurrency: "USDT", Holdings: []portfolio.Holding{{Asset: "<script>alert(1)</script>"}}}, Positions: []okx.Position{{InstID: "ETH-USDT-SWAP", PosID: "SECRET_ID"}}}}
	if err := WriteAccount(path, r); err != nil {
		t.Fatal(err)
	}
	if err := WriteAccount(path, r); !os.IsExist(err) {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	body := string(raw)
	if err != nil || strings.Contains(body, "<script>") || strings.Contains(body, "SECRET_ID") || !strings.Contains(body, "ETH-USDT-SWAP") || !strings.Contains(body, "Content-Security-Policy") {
		t.Fatal("unsafe or missing data", err)
	}
}
