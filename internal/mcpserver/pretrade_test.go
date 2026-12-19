package mcpserver

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testPlan(stop string) entryPlan {
	return entryPlan{Reason: "fixture", Stop: stop, Budget: "5", CostBps: 10, MaxSize: "100"}
}

func TestEntryPlanRequired(t *testing.T) {
	dir := t.TempDir()
	ex, do := tradingSession(t, newFake().tradeKey(), Options{RiskDir: dir})
	args := map[string]any{"instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000"}
	if _, msg := do("place_order", args); !strings.Contains(msg, "plan required") {
		t.Fatal(msg)
	}
	for _, change := range []func(*entryPlan){
		func(p *entryPlan) { p.Reason = " " }, func(p *entryPlan) { p.MaxSize = "0.0009" }, func(p *entryPlan) { p.Stop = "96000" }, func(p *entryPlan) { p.Stop = "94000.01" }, func(p *entryPlan) { p.Budget = "6" }, func(p *entryPlan) { p.CostBps = 0 }, func(p *entryPlan) { p.Budget = "1" },
	} {
		p := testPlan("94000")
		change(&p)
		args["plan"] = p
		if _, msg := do("place_order", args); !strings.Contains(msg, "plan") {
			t.Fatal(p, msg)
		}
	}
	args["plan"] = testPlan("94000")
	args["stop_loss_trigger_price"] = "93000"
	if _, msg := do("place_order", args); !strings.Contains(msg, "differs") {
		t.Fatal(msg)
	}
	args["stop_loss_trigger_price"] = "94000"
	args["stop_loss_order_price"] = "89000"
	if _, msg := do("place_order", args); !strings.Contains(msg, "estimated loss") {
		t.Fatal(msg)
	}
	data, err := os.ReadFile(filepath.Join(dir, "refusals.jsonl"))
	if err != nil || ex.writes() != 0 || bytes.Count(data, []byte("\n")) != 10 || bytes.Contains(data, []byte("fixture")) || !bytes.Contains(data, []byte("plan required")) {
		t.Fatal(err, string(data), ex.calls)
	}
}
func TestPlanBatchLimit(t *testing.T) {
	ex := newFake().tradeKey()
	cs := connect(t, ex, Options{Trading: true})
	item := map[string]any{"instrument": "BTC-USDT", "side": "buy", "order_type": "market", "size": "0.001", "plan": testPlan("97000")}
	if _, msg := call[BatchResult](t, cs, "place_batch_orders", map[string]any{"orders": []any{item, item}}); !strings.Contains(msg, "combined risk") || ex.writes() != 0 {
		t.Fatal(msg)
	}
}
