package export

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"ro-binance-mcp/internal/portfolio"
)

func TestSaveProtectedAndRejectOverwrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	value := "10"
	snap := portfolio.Snapshot{GeneratedAt: time.Now().UTC(), Scope: "spot", TotalEstimatedUSDT: "10", Positions: []portfolio.Position{{Asset: "BTC", Quantity: "1", PriceUSDT: &value, ValueUSDT: &value, Valued: true}}}
	paths, err := Save(dir, "both", snap)
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("wanted two outputs: %v", paths)
	}
	for _, p := range paths {
		stat, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && stat.Mode().Perm() != 0600 {
			t.Fatalf("insecure file permissions %v", stat.Mode())
		}
	}
	if _, err := Save(dir, "both", snap); err == nil {
		t.Fatal("must not overwrite existing snapshot")
	}
}

func TestCSVFormulaProtection(t *testing.T) {
	for _, s := range []string{"=1+1", "+SUM(1)", "-A1", "@SUM(1)"} {
		if !strings.HasPrefix(safeCSV(s), "'") {
			t.Errorf("unsafe CSV %q", s)
		}
	}
}

func TestRejectInsecureDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows permissions semantics differ")
	}
	dir := filepath.Join(t.TempDir(), "public")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := validateDirectory(dir); err == nil {
		t.Fatal("expected public directory rejection")
	}
}
