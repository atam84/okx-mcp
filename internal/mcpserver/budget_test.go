package mcpserver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestStrategyBudgets(t *testing.T) {
	isolateData(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "budgets.json")
	write := func(s string) {
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"T-": {"allow_new_buys": false}, "G-": {"max_open_usdt": "150"}, "default": {"max_new_usdt_per_day": "100"}}`)
	ex, do := tradingSession(t, closesFake(), Options{RiskDir: dir, BudgetsFile: file})
	buy := func(tag, size string) map[string]any {
		return map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": size, "price": "95000", "tag": tag}
	}

	// T takes no new USDT, but may buy back a sale it closes.
	if _, msg := do("place_order", buy("T-BTC-1", "0.001")); !strings.Contains(msg, "strategy budget T refuses new buys") {
		t.Fatal(msg)
	}
	back := map[string]any{"closes": "700", "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "99000", "tag": "T-BTC-2"}
	if _, msg := do("place_order", back); msg != "" {
		t.Fatal(msg)
	}
	trigger := map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "size": "0.001", "trigger_price": "95000", "order_price": "95000", "tag": "T-BTC-3"}
	if _, msg := do("place_trigger_order", trigger); !strings.Contains(msg, "strategy budget T") {
		t.Fatal(msg)
	}

	// G: 95 open, then a second 95 would pass 150, alone or in a batch.
	g, msg := do("place_order", buy("G-BTC-1", "0.001"))
	if msg != "" {
		t.Fatal(msg)
	}
	if _, msg := do("place_order", buy("G-BTC-2", "0.001")); !strings.Contains(msg, "strategy budget G: 95 USDT open plus this buy's 95 exceeds max_open_usdt 150") {
		t.Fatal(msg)
	}
	batch := map[string]any{"orders": []map[string]any{buy("G-BTC-3", "0.0003"), buy("G-BTC-4", "0.0003")}}
	if _, msg := call[BatchResult](t, connectSame(t, ex, dir, file), "place_batch_orders", batch); !strings.Contains(msg, "exceeds max_open_usdt") {
		t.Fatal(msg)
	}
	// An amendment counts what it adds: +1 USDT fits, +57.6 does not.
	if _, msg := do("amend_order", map[string]any{"plan": testPlan("95000"), "instrument": "BTC-USDT", "order_id": g.OrderID, "new_price": "96000"}); msg != "" {
		t.Fatal(msg)
	}
	ex.mu.Lock()
	o := ex.details[g.OrderID]
	o.Px = "96000"
	ex.details[g.OrderID] = o
	ex.mu.Unlock()
	if _, msg := do("amend_order", map[string]any{"plan": testPlan("95000"), "instrument": "BTC-USDT", "order_id": g.OrderID, "new_size": "0.0016"}); !strings.Contains(msg, "strategy budget G") {
		t.Fatal(msg)
	}

	// Untagged buys fall under the default: 95 of new buys today, then no more.
	if _, msg := do("place_order", buy("", "0.001")); msg != "" {
		t.Fatal(msg)
	}
	if _, msg := do("place_order", buy("X-BTC-1", "0.0001")); !strings.Contains(msg, "strategy budget default") {
		t.Fatal(msg)
	}

	// get_strategy_pnl shows the budgets and their use.
	r, msg := call[StrategyPnLResult](t, connectSame(t, ex, dir, file), "get_strategy_pnl", map[string]any{"offline": true})
	if msg != "" || len(r.Budgets) != 3 || r.Budgets[0].Budget != "G" || r.Budgets[0].OpenUSDT != "96" || r.Budgets[2].NewUSDT24h != "95" || r.Budgets[1].AllowNewBuys {
		t.Fatalf("%+v %s", r.Budgets, msg)
	}

	// A broken file refuses buys and nothing else; sales still go.
	write(`{"T-": {"allow_new_buys": "no"}}`)
	if _, msg := do("place_order", buy("G-BTC-5", "0.0001")); !strings.Contains(msg, "strategy budget unavailable, nothing was sent") {
		t.Fatal(msg)
	}
	sell := map[string]any{"instrument": "BTC-USDT", "side": "sell", "order_type": "limit", "size": "0.001", "price": "99000", "tag": "T-BTC-4"}
	if _, msg := do("place_order", sell); msg != "" {
		t.Fatal(msg)
	}
	sent := 0
	ex.mu.Lock()
	for _, p := range ex.placed {
		if p.Side == "buy" {
			sent++
		}
	}
	ex.mu.Unlock()
	if sent != 3 || len(ex.algoPlaced) != 0 || len(ex.amended) != 1 {
		t.Fatalf("buys sent %d, algo %d, amended %d", sent, len(ex.algoPlaced), len(ex.amended))
	}
	refusals, _ := os.ReadFile(filepath.Join(dir, "refusals.jsonl"))
	if n := bytes.Count(refusals, []byte(`"reason":"strategy budget"`)); n != 7 {
		t.Fatalf("%d budget refusals: %s", n, refusals)
	}
}

// connectSame opens a second client on the same fake exchange and files.
func connectSame(t *testing.T, ex *fakeExchange, dir, file string) *mcp.ClientSession {
	t.Helper()
	return connect(t, ex, Options{Trading: true, RiskDir: dir, BudgetsFile: file})
}
