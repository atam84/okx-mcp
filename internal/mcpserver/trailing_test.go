package mcpserver

import (
	"maps"
	"testing"
)

func TestTrailingCash(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	args := map[string]any{"instrument": "BTC-USDT", "size": "0.005", "callback_ratio": "0.02", "activation_price": "105000"}
	r, msg := do("place_trailing_stop", args)
	if msg != "" || r.AlgoID != "77" || r.Order.ActivePrice != "105000" || r.Order.CallbackRatio != "0.02" || *r.EstimatedValueUSDT != "525" {
		t.Fatal(r, msg)
	}
	req := ex.algoPlaced[0]
	if req.OrdType != "move_order_stop" || req.TgtCcy != "base_ccy" || req.Side != "sell" || req.CallbackSpread != "" || req.TdMode != "cash" {
		t.Fatal(req)
	}
	for k, v := range map[string]string{"callback_spread": "1", "callback_ratio": "1", "size": "0.02", "activation_price": "99999", "position_side": "long", "instrument": "BTC-USD-SWAP"} {
		a := maps.Clone(args)
		a[k] = v
		if _, msg := do("place_trailing_stop", a); msg == "" || ex.writes() != 1 {
			t.Fatal(k, msg)
		}
	}
	delete(args, "callback_ratio")
	if _, msg := do("place_trailing_stop", args); msg == "" {
		t.Fatal("missing callback")
	}
	args["callback_spread"] = "1.01"
	if _, msg := do("place_trailing_stop", args); msg == "" {
		t.Fatal("unaligned spread")
	}
}
func TestTrailingSwap(t *testing.T) {
	for _, mode := range []string{"net", "short"} {
		f := withPositions(newFake().tradeKey())
		if mode == "short" {
			f.config.PosMode = "long_short_mode"
			f.positions[0].PosSide = "short"
			f.positions[0].Pos = "5"
		}
		ex, do := tradingSession(t, f, Options{})
		args := map[string]any{"instrument": "ETH-USDT-SWAP", "size": "5", "callback_spread": "15"}
		r, msg := do("place_trailing_stop", args)
		if msg != "" || r.LimitApplies || r.Order.Side != "buy" || r.Order.ReduceOnly != (mode == "net") || r.Order.CallbackSpread != "15" || mode == "short" && r.Order.PositionSide != "short" {
			t.Fatal(r, msg)
		}
		args["size"] = "6"
		if _, msg = do("place_trailing_stop", args); msg == "" || ex.writes() != 1 {
			t.Fatal(msg)
		}
		ex.config.Perm = "read_only"
		args["size"] = "1"
		if _, msg = do("place_trailing_stop", args); msg == "" || ex.writes() != 1 {
			t.Fatal(msg)
		}
	}
}
