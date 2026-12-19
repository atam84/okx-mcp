package mcpserver

import (
	"context"
	"okx-mcp/internal/okx"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDrawdownPeak(t *testing.T) {
	ex := newFake().tradeKey()
	opts := Options{RiskDir: t.TempDir(), Now: func() time.Time { return testNow }, MaxDrawdownBps: 1000}
	check := func(eq okx.Text, uid string, want bool) {
		t.Helper()
		ex.balance.TotalEq = eq
		s := service{ex: ex, opts: opts}
		if err := s.checkDrawdown(context.Background(), uid, true); (err == nil) != want {
			t.Fatal(eq, uid, err)
		}
	}
	check("100", "1", true)
	check("120", "1", true)
	check("108", "1", false)
	check("108.01", "1", true)
	check("80", "2", true)
	opts.Demo = true
	check("80", "1", true)
	opts.Demo = false
	check("80", "1", false)
	check("", "1", false)
	check("100", "", false)
	ex.balance.UTime = ms(testNow.Add(-2 * time.Minute))
	check("150", "1", false)
	ex.balance.UTime = ms(testNow)
	files, err := filepath.Glob(filepath.Join(opts.RiskDir, "*", "peak-usd"))
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	for _, file := range files {
		if err := os.WriteFile(file, []byte("bad"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check("150", "1", false)
}
func TestDrawdownBlocksOnlyNewExposure(t *testing.T) {
	opts := Options{Trading: true, RiskDir: t.TempDir()}
	ex := newFake().tradeKey()
	cs := connect(t, ex, opts)
	item := map[string]any{"plan": testPlan("99000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "market", "size": "0.001"}
	if _, msg := call[OrderResult](t, cs, "place_order", item); msg != "" {
		t.Fatal(msg)
	}
	ex.balance.TotalEq = "23750"
	if _, msg := call[OrderResult](t, cs, "place_order", item); !strings.Contains(msg, "drawdown") {
		t.Fatal(msg)
	}
	if _, msg := call[BatchResult](t, cs, "place_batch_orders", map[string]any{"orders": []any{item, item}}); !strings.Contains(msg, "drawdown") {
		t.Fatal(msg)
	}
	if _, msg := call[OrderResult](t, cs, "place_trigger_order", map[string]any{"plan": testPlan("89800"), "instrument": "BTC-USDT", "side": "buy", "trigger_price": "90000", "order_price": "89900", "size": "0.001"}); !strings.Contains(msg, "drawdown") {
		t.Fatal(msg)
	}
	if ex.writes() != 1 {
		t.Fatal(ex.calls)
	}
	ex.balance.TotalEq = ""
	item["side"] = "sell"
	if _, msg := call[OrderResult](t, cs, "place_order", item); msg != "" {
		t.Fatal(msg)
	}
	item["instrument"], item["size"], item["reduce_only"] = "BTC-USDT-SWAP", "2", true
	if _, msg := call[OrderResult](t, cs, "place_order", item); msg != "" {
		t.Fatal(msg)
	}
	if ex.writes() != 3 || ex.callCount("Balance") != 4 {
		t.Fatal(ex.calls)
	}
}
