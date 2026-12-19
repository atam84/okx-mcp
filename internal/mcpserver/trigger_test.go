package mcpserver

import (
	"maps"
	"testing"

	"okx-mcp/internal/okx"
)

func TestTriggerOrder(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	args := map[string]any{"plan": testPlan("97900"), "instrument": "BTC-USDT", "side": "buy", "size": "0.01", "trigger_price": "99000", "order_price": "98000"}
	r, msg := do("place_trigger_order", args)
	if msg != "" || r.Order.TriggerPrice != "99000" || r.Order.Price != "98000" || *r.EstimatedValueUSDT != "990" || len(ex.placed) != 0 {
		t.Fatal(r, msg)
	}
	req := ex.algoPlaced[0]
	if req.OrdType != "trigger" || req.TriggerPx != "99000" || req.OrderPx != "98000" || req.TriggerPxType != "last" || req.Side != "buy" {
		t.Fatal(req)
	}
	for k, v := range map[string]string{"size": "0.02", "trigger_price_type": "index", "trigger_price": "100000.1", "order_price": "98000.02", "size_unit": "quote"} {
		a := maps.Clone(args)
		a[k] = v
		if _, msg = do("place_trigger_order", a); msg == "" || ex.writes() != 1 {
			t.Fatal(k, msg)
		}
	}
	args["order_price"] = "market"
	if _, msg = do("place_trigger_order", args); msg == "" {
		t.Fatal("ambiguous Spot market buy size")
	}
	args["size_unit"], args["size"] = "quote", "50"
	r, msg = do("place_trigger_order", args)
	if msg != "" || ex.algoPlaced[1].OrderPx != "-1" || r.Order.SizeUnit != "quote" || *r.EstimatedValueUSDT != "50" {
		t.Fatal(r, msg)
	}
	if algoOrderView(okx.AlgoOrder{InstType: "SPOT", OrdType: "trigger", Side: "buy", OrdPx: "-1"}).SizeUnit != "quote" {
		t.Fatal("wrong unit")
	}
}
func TestTriggerSwap(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	args := map[string]any{"instrument": "ETH-USDT-SWAP", "size": "5", "side": "sell", "trigger_price": "2200", "order_price": "market", "trigger_price_type": "mark", "reduce_only": true}
	r, msg := do("place_trigger_order", args)
	if msg != "" || r.LimitApplies || r.Order.TriggerPriceType != "mark" || !ex.algoPlaced[0].ReduceOnly || r.Order.SizeUnit != "contracts" {
		t.Fatal(r, msg)
	}
	args["reduce_only"] = false
	if _, msg = do("place_trigger_order", args); msg == "" || ex.writes() != 1 {
		t.Fatal("cap bypass")
	}
}
