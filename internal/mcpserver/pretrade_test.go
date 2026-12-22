package mcpserver

import (
	"bytes"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"okx-mcp/internal/okx"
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

// Plans produced by the plan-builder plugin for its reference cases pass the
// server's own estimate, and one cent less of budget does not (PL-06).
func TestPlanBuilderPlansPassPlanRisk(t *testing.T) {
	s := service{opts: Options{}}
	r := func(text string) *big.Rat { n, _ := new(big.Rat).SetString(text); return n }
	for _, c := range []struct {
		side, tick, size, price, value, inv, stopLimit, budget, tight string
		cost                                                          int
	}{
		{"buy", "0.01", "1.0426", "125.40", "130.74204", "121", "", "4.99", "4.97", 30},
		{"buy", "0.01", "0.2", "100", "20", "85", "", "3.07", "3.05", 30},
		{"sell", "0.01", "3", "2000", "60", "2050", "", "1.69", "1.67", 30},
		{"buy", "0.1", "1", "100", "100", "98", "97.5", "2.71", "2.69", 20},
	} {
		inst := okx.Instrument{TickSz: okx.Text(c.tick)}
		var stops []okx.AttachedAlgo
		if c.stopLimit != "" {
			stops = append(stops, okx.AttachedAlgo{SlTriggerPx: okx.Text(c.inv), SlOrdPx: okx.Text(c.stopLimit)})
		}
		p := entryPlan{Reason: "r", MaxSize: c.size, Stop: c.inv, CostBps: c.cost, Budget: c.budget}
		if _, err := s.planRisk(&p, inst, c.side, r(c.size), r(c.price), r(c.value), stops...); err != nil {
			t.Fatal(c, err)
		}
		p.Budget = c.tight
		if _, err := s.planRisk(&p, inst, c.side, r(c.size), r(c.price), r(c.value), stops...); err == nil {
			t.Fatal("budget below the estimate accepted", c)
		}
	}
}
