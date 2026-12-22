package mcpserver

import (
	"math/big"
	"strings"
	"testing"

	"okx-mcp/internal/okx"
)

func tradingSession(t *testing.T, ex *fakeExchange, opts Options) (*fakeExchange, func(name string, args map[string]any) (OrderResult, string)) {
	t.Helper()
	opts.Trading = true
	cs := connect(t, ex, opts)
	return ex, func(name string, args map[string]any) (OrderResult, string) {
		return call[OrderResult](t, cs, name, args)
	}
}

func TestPlaceSpotLimitOrder(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	r, errText := do("place_order", map[string]any{"plan": testPlan("94000"), "instrument": "btc-usdt", "side": "BUY", "order_type": "limit", "size": "0.001", "price": "95000"})
	if errText != "" {
		t.Fatal(errText)
	}
	if len(ex.placed) != 1 {
		t.Fatalf("placed %+v", ex.placed)
	}
	req := ex.placed[0]
	// Futures mode trades Spot without margin.
	if req.InstID != "BTC-USDT" || req.TdMode != "cash" || req.Side != "buy" || req.OrdType != "limit" || req.Sz != "0.001" ||
		req.Px != "95000" || req.TgtCcy != "" || req.PosSide != "" || req.ReduceOnly || !strings.HasPrefix(req.ClOrdID, "mcp") || len(req.ClOrdID) > 32 {
		t.Fatalf("request %+v", req)
	}
	if r.Action != "placed" || r.OrderID != "91" || r.ClientOrderID != req.ClOrdID || *r.EstimatedValueUSDT != "95" || !r.LimitApplies ||
		r.OrderLimitUSDT != "1000" || r.Order == nil || r.Order.State != "live" || r.DemoTrading {
		t.Fatalf("result %+v", r)
	}
	// Every order request re-checks the key with OKX first.
	if ex.callCount("AccountConfig") != 1 {
		t.Fatalf("calls %v", ex.calls)
	}
	if _, errText := do("place_order", map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000"}); errText != "" {
		t.Fatal(errText)
	}
	if ex.callCount("AccountConfig") != 2 {
		t.Fatalf("permissions not re-checked: %v", ex.calls)
	}
}

func TestSpotMarketOrderUnits(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	r, errText := do("place_order", map[string]any{"plan": testPlan("99000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "market", "size": "100", "size_unit": "quote"})
	if errText != "" {
		t.Fatal(errText)
	}
	if req := ex.placed[0]; req.TgtCcy != "quote_ccy" || !req.BanAmend || req.Px != "" || *r.EstimatedValueUSDT != "100" {
		t.Fatalf("request %+v result %+v", req, r)
	}
	// Base-unit market orders are valued at the last price.
	r, errText = do("place_order", map[string]any{"instrument": "BTC-USDT", "side": "sell", "order_type": "market", "size": "0.005"})
	if errText != "" || ex.placed[1].TgtCcy != "base_ccy" || *r.EstimatedValueUSDT != "500" {
		t.Fatalf("base market order %+v %+v %s", ex.placed[1], r, errText)
	}
	for _, bad := range []map[string]any{
		{"instrument": "BTC-USDT", "side": "buy", "order_type": "market", "size": "100", "price": "1"},
		{"instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "100", "size_unit": "quote", "price": "90000"},
	} {
		if _, errText := do("place_order", bad); errText == "" {
			t.Errorf("accepted %v", bad)
		}
	}
	if len(ex.placed) != 2 {
		t.Fatalf("invalid orders sent: %+v", ex.placed)
	}
}

func TestOrderValueLimit(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{MaxOrderUSDT: big.NewRat(1000, 1)})
	// 0.02 BTC at 95000 is 1900 USDT.
	if _, errText := do("place_order", map[string]any{"instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.02", "price": "95000"}); !strings.Contains(errText, "above the per-order limit of 1000 USDT") {
		t.Fatalf("expected the limit, got %q", errText)
	}
	// Spot sells are limited too.
	if _, errText := do("place_order", map[string]any{"instrument": "BTC-USDT", "side": "sell", "order_type": "market", "size": "0.02"}); !strings.Contains(errText, "per-order limit") {
		t.Fatalf("expected the limit on a sell, got %q", errText)
	}
	// 2 contracts of 0.01 BTC at 100000 open 2000 USDT of exposure.
	if _, errText := do("place_order", map[string]any{"instrument": "BTC-USDT-SWAP", "side": "buy", "order_type": "market", "size": "2"}); !strings.Contains(errText, "per-order limit") {
		t.Fatalf("expected the limit on a swap, got %q", errText)
	}
	if len(ex.placed) != 0 {
		t.Fatalf("orders above the limit were sent: %+v", ex.placed)
	}
	// Reducing a position is never blocked by the limit.
	r, errText := do("place_order", map[string]any{"instrument": "BTC-USDT-SWAP", "side": "sell", "order_type": "market", "size": "2", "reduce_only": true})
	if errText != "" || len(ex.placed) != 1 || !ex.placed[0].ReduceOnly || ex.placed[0].TdMode != "cross" || r.LimitApplies || *r.EstimatedValueUSDT != "2000" {
		t.Fatalf("reduce-only order %+v %+v %s", ex.placed, r, errText)
	}
}

func TestLongShortPositionMode(t *testing.T) {
	ex := newFake().tradeKey()
	ex.config.PosMode = "long_short_mode"
	ex, do := tradingSession(t, ex, Options{})
	if _, errText := do("place_order", map[string]any{"instrument": "ETH-USDT-SWAP", "side": "buy", "order_type": "limit", "size": "1", "price": "2200"}); !strings.Contains(errText, "position_side long or short") {
		t.Fatalf("expected a position_side error, got %q", errText)
	}
	r, errText := do("place_order", map[string]any{"plan": testPlan("2190"), "instrument": "ETH-USDT-SWAP", "side": "buy", "order_type": "limit", "size": "1",
		"price": "2200", "position_side": "long", "margin_mode": "isolated"})
	if errText != "" || ex.placed[0].PosSide != "long" || ex.placed[0].TdMode != "isolated" || !r.LimitApplies || *r.EstimatedValueUSDT != "220" {
		t.Fatalf("open long %+v %+v %s", ex.placed, r, errText)
	}
	// sell+long closes the long: exempt from the limit, whatever its size.
	r, errText = do("place_order", map[string]any{"instrument": "ETH-USDT-SWAP", "side": "sell", "order_type": "market", "size": "100", "position_side": "long"})
	if errText != "" || r.LimitApplies || ex.placed[1].ReduceOnly {
		t.Fatalf("closing order %+v %+v %s", ex.placed, r, errText)
	}
	if _, errText := do("place_order", map[string]any{"instrument": "ETH-USDT-SWAP", "side": "buy", "order_type": "market", "size": "1",
		"position_side": "long", "reduce_only": true}); !strings.Contains(errText, "opens or adds") {
		t.Fatalf("reduce_only on an opening order: %q", errText)
	}
}

func TestOrderRulesAreCheckedBeforeSending(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	cases := map[string]map[string]any{
		"below the minimum":        {"instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.000001", "price": "95000"},
		"multiple of the lot size": {"instrument": "BTC-USDT-SWAP", "side": "buy", "order_type": "limit", "size": "0.015", "price": "95000"},
		"multiple of the tick":     {"instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000.05"},
		"positive decimal":         {"instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "1e-3", "price": "95000"},
		"buy or sell":              {"instrument": "BTC-USDT", "side": "long", "order_type": "limit", "size": "0.001", "price": "95000"},
		"order_type must be":       {"instrument": "BTC-USDT", "side": "buy", "order_type": "stop", "size": "0.001", "price": "95000"},
		"inverse":                  {"instrument": "BTC-USD-SWAP", "side": "buy", "order_type": "market", "size": "1"},
		"can be traded":            {"instrument": "BTC-USDT-261225", "side": "buy", "order_type": "market", "size": "1"},
		"swaps only":               {"instrument": "BTC-USDT", "side": "buy", "order_type": "market", "size": "0.001", "reduce_only": true},
		"net position mode":        {"instrument": "BTC-USDT-SWAP", "side": "buy", "order_type": "market", "size": "0.01", "position_side": "long"},
	}
	for want, args := range cases {
		if _, errText := do("place_order", args); !strings.Contains(errText, want) {
			t.Errorf("%v: expected %q, got %q", args, want, errText)
		}
	}
	if ex.writes() != 0 {
		t.Fatalf("invalid orders were sent: %+v", ex.placed)
	}
}

func TestAttachedTakeProfitAndStopLoss(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	base := map[string]any{"plan": testPlan("90000"), "instrument": "BTC-USDT-SWAP", "side": "buy", "order_type": "limit", "size": "0.05", "price": "95000"}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range base {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}
	if _, errText := do("place_order", with(map[string]any{"take_profit_trigger_price": "90000"})); !strings.Contains(errText, "above the limit price") {
		t.Fatalf("take-profit below a long's entry: %q", errText)
	}
	if _, errText := do("place_order", with(map[string]any{"stop_loss_order_price": "90000"})); !strings.Contains(errText, "needs its trigger") {
		t.Fatalf("order price without trigger: %q", errText)
	}
	if _, errText := do("place_order", with(map[string]any{"stop_loss_trigger_price": "90000", "trigger_price_type": "bid"})); !strings.Contains(errText, "last, mark or index") {
		t.Fatalf("bad trigger type: %q", errText)
	}
	r, errText := do("place_order", with(map[string]any{"take_profit_trigger_price": "105000", "stop_loss_trigger_price": "90000",
		"stop_loss_order_price": "89000", "trigger_price_type": "mark"}))
	if errText != "" {
		t.Fatal(errText)
	}
	attach := ex.placed[0].AttachAlgoOrds
	// The TP/SL takes a client ID derived from the order's, so its fills inherit the order's tag.
	if len(attach) != 1 || attach[0] != (okx.AttachAlgoRequest{AttachAlgoClOrdID: ex.placed[0].ClOrdID + "a", TpTriggerPx: "105000", TpOrdPx: "-1", TpTriggerPxType: "mark",
		SlTriggerPx: "90000", SlOrdPx: "89000", SlTriggerPxType: "mark"}) {
		t.Fatalf("attached %+v", attach)
	}
	if !strings.Contains(strings.Join(r.Notes, " "), "once the order fills") {
		t.Fatalf("notes %v", r.Notes)
	}
	// On Spot, TP/SL go only on buys.
	if _, errText := do("place_order", map[string]any{"instrument": "BTC-USDT", "side": "sell", "order_type": "limit", "size": "0.001",
		"price": "99000", "stop_loss_trigger_price": "100000"}); !strings.Contains(errText, "buy order only") {
		t.Fatalf("spot sell with TP/SL: %q", errText)
	}
}

func TestTradingNeedsAKeyThatMayTrade(t *testing.T) {
	cases := map[string]string{"read_only": "no Trade permission", "read_only,trade,withdraw": "Withdraw"}
	for perm, want := range cases {
		ex := newFake()
		ex.config.Perm = perm
		ex, do := tradingSession(t, ex, Options{})
		for name, args := range map[string]map[string]any{
			"place_order":       {"instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000"},
			"cancel_order":      {"instrument": "BTC-USDT", "order_id": "1"},
			"cancel_algo_order": {"instrument": "BTC-USDT", "algo_id": "1"},
			"close_position":    {"instrument": "BTC-USDT-SWAP"},
		} {
			if _, errText := do(name, args); !strings.Contains(errText, "refusing to trade") || !strings.Contains(errText, want) {
				t.Errorf("%s with %s: %q", name, perm, errText)
			}
		}
		if ex.writes() != 0 {
			t.Fatalf("a request was sent with key %s", perm)
		}
	}
}

func TestSpotModeCannotTradeSwaps(t *testing.T) {
	ex := newFake().tradeKey()
	ex.config.AcctLv = okx.AcctSpot
	ex, do := tradingSession(t, ex, Options{})
	if _, errText := do("place_order", map[string]any{"instrument": "BTC-USDT-SWAP", "side": "buy", "order_type": "market", "size": "0.01"}); !strings.Contains(errText, "Spot mode") {
		t.Fatalf("got %q", errText)
	}
	ex.config.AcctLv = okx.AcctMultiCurrency
	ex.config.AutoLoan = "true"
	r, errText := do("place_order", map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000"})
	if errText != "" || ex.placed[0].TdMode != "cross" || !strings.Contains(strings.Join(r.Notes, " "), "borrows automatically") {
		t.Fatalf("multi-currency Spot order %+v %+v %s", ex.placed, r, errText)
	}
}

func TestFailedOrdersAreNeverRetried(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	args := map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000"}

	ex.writeErr = &okx.TransportError{Path: "/api/v5/trade/order", Reason: "request failed (check network/TLS): timeout"}
	_, errText := do("place_order", args)
	if !strings.Contains(errText, "could not confirm") || !strings.Contains(errText, "do not send it again") ||
		!strings.Contains(errText, ex.placed[0].ClOrdID) {
		t.Fatalf("unknown outcome: %q", errText)
	}

	ex.writeErr = &okx.APIError{Path: "/api/v5/trade/order", Status: 200, Code: "1", SCode: "51008", Message: "Order failed. Insufficient USDT balance in account."}
	if _, errText := do("place_order", args); !strings.Contains(errText, "OKX did not place the order") || !strings.Contains(errText, "Insufficient USDT") {
		t.Fatalf("rejection: %q", errText)
	}
	if len(ex.placed) != 2 {
		t.Fatalf("expected exactly one request per call, got %d", len(ex.placed))
	}
}

func TestAmendOrder(t *testing.T) {
	ex := newFake().tradeKey()
	ex.details["5"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "5", ClOrdID: "mcpabc", Side: "buy", OrdType: "limit",
		State: "partially_filled", Px: "95000", Sz: "0.004", AccFillSz: "0.001"}
	ex, do := tradingSession(t, ex, Options{})
	r, errText := do("amend_order", map[string]any{"plan": testPlan("95000"), "instrument": "BTC-USDT", "order_id": "5", "new_price": "96000"})
	if errText != "" {
		t.Fatal(errText)
	}
	if req := ex.amended[0]; req.OrdID != "5" || req.NewPx != "96000" || req.NewSz != "" || req.ReqID == "" || *r.EstimatedValueUSDT != "384" {
		t.Fatalf("amend %+v result %+v", req, r)
	}
	for want, args := range map[string]map[string]any{
		"per-order limit":     {"instrument": "BTC-USDT", "order_id": "5", "new_size": "0.02"},
		"already filled":      {"instrument": "BTC-USDT", "order_id": "5", "new_size": "0.001"},
		"new_size, new_price": {"instrument": "BTC-USDT", "order_id": "5"},
		"tick size":           {"instrument": "BTC-USDT", "order_id": "5", "new_price": "96000.01"},
		"does not exist":      {"instrument": "BTC-USDT", "order_id": "6", "new_price": "96000"},
	} {
		if _, errText := do("amend_order", args); !strings.Contains(errText, want) {
			t.Errorf("%v: expected %q, got %q", args, want, errText)
		}
	}
	ex.details["5"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "5", State: "filled"}
	if _, errText := do("amend_order", map[string]any{"instrument": "BTC-USDT", "order_id": "5", "new_price": "96000"}); !strings.Contains(errText, "only open orders") {
		t.Fatalf("amend a filled order: %q", errText)
	}
	if len(ex.amended) != 1 {
		t.Fatalf("invalid amendments sent: %+v", ex.amended)
	}
}

func TestCancelOrders(t *testing.T) {
	ex := newFake().tradeKey()
	ex.details["5"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "5", State: "canceled"}
	ex, do := tradingSession(t, ex, Options{})
	r, errText := do("cancel_order", map[string]any{"instrument": "BTC-USDT", "order_id": "5"})
	if errText != "" || ex.canceled[0] != (okx.CancelRequest{InstID: "BTC-USDT", OrdID: "5"}) || r.Action != "canceled" || r.Order.State != "canceled" {
		t.Fatalf("cancel %+v %+v %s", ex.canceled, r, errText)
	}
	r, errText = do("cancel_algo_order", map[string]any{"instrument": "ETH-USDT-SWAP", "algo_id": "3"})
	if errText != "" || ex.algoCanceled[0] != (okx.CancelAlgoRequest{InstID: "ETH-USDT-SWAP", AlgoID: "3"}) || r.AlgoID != "3" {
		t.Fatalf("cancel algo %+v %+v %s", ex.algoCanceled, r, errText)
	}
	if _, errText := do("cancel_algo_order", map[string]any{"instrument": "ETH-USDT-SWAP", "algo_id": "3; drop"}); errText == "" {
		t.Fatal("bad algo ID accepted")
	}
	ex.writeErr = &okx.APIError{Path: "/api/v5/trade/cancel-order", Status: 200, Code: "1", SCode: "51400", Message: "Order cancellation failed as the order has been filled, canceled or does not exist."}
	if _, errText := do("cancel_order", map[string]any{"instrument": "BTC-USDT", "order_id": "5"}); !strings.Contains(errText, "OKX did not cancel the order") {
		t.Fatalf("rejected cancel: %q", errText)
	}
}

func TestTakeProfitStopLossForAPosition(t *testing.T) {
	ex := withPositions(newFake().tradeKey())
	ex, do := tradingSession(t, ex, Options{MaxOrderUSDT: big.NewRat(10, 1)})
	// The ETH position is a 5-contract short marked at 2300.
	if _, errText := do("place_tp_sl", map[string]any{"instrument": "ETH-USDT-SWAP", "take_profit_trigger_price": "2400"}); !strings.Contains(errText, "below the mark price") {
		t.Fatalf("take-profit above a short's mark: %q", errText)
	}
	r, errText := do("place_tp_sl", map[string]any{"instrument": "ETH-USDT-SWAP", "take_profit_trigger_price": "2000", "stop_loss_trigger_price": "2600"})
	if errText != "" {
		t.Fatal(errText)
	}
	req := ex.algoPlaced[0]
	if req.OrdType != "oco" || req.Side != "buy" || req.TdMode != "cross" || req.CloseFraction != "1" || req.Sz != "" || !req.ReduceOnly ||
		req.TpOrdPx != "-1" || req.SlOrdPx != "-1" || req.PosSide != "" {
		t.Fatalf("algo request %+v", req)
	}
	// Closing a position is never blocked by the (here tiny) limit.
	if r.AlgoID != "77" || r.LimitApplies || *r.EstimatedValueUSDT != "1150" || r.Order == nil || !r.Order.ClosePosition {
		t.Fatalf("result %+v", r)
	}
	if _, errText := do("place_tp_sl", map[string]any{"instrument": "ETH-USDT-SWAP", "stop_loss_trigger_price": "2600", "size": "6"}); !strings.Contains(errText, "larger than the position") {
		t.Fatalf("size above the position: %q", errText)
	}
	if _, errText := do("place_tp_sl", map[string]any{"instrument": "SOL-USDT-SWAP", "stop_loss_trigger_price": "100"}); errText == "" {
		t.Fatal("TP/SL on an instrument without a position")
	}
	if len(ex.algoPlaced) != 1 {
		t.Fatalf("invalid TP/SL sent: %+v", ex.algoPlaced)
	}
}

func TestTakeProfitStopLossForASpotHolding(t *testing.T) {
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	if _, errText := do("place_tp_sl", map[string]any{"instrument": "BTC-USDT", "stop_loss_trigger_price": "90000"}); !strings.Contains(errText, "size is required") {
		t.Fatalf("spot TP/SL without size: %q", errText)
	}
	r, errText := do("place_tp_sl", map[string]any{"instrument": "BTC-USDT", "size": "0.005", "stop_loss_trigger_price": "90000", "stop_loss_order_price": "89900"})
	if errText != "" {
		t.Fatal(errText)
	}
	if req := ex.algoPlaced[0]; req.OrdType != "conditional" || req.Side != "sell" || req.TdMode != "cash" || req.Sz != "0.005" ||
		req.TgtCcy != "base_ccy" || req.SlOrdPx != "89900" || req.ReduceOnly || *r.EstimatedValueUSDT != "450" || !r.LimitApplies {
		t.Fatalf("spot TP/SL %+v %+v", req, r)
	}
	if _, errText := do("place_tp_sl", map[string]any{"instrument": "BTC-USDT", "size": "0.02", "take_profit_trigger_price": "120000"}); !strings.Contains(errText, "per-order limit") {
		t.Fatalf("spot TP/SL above the limit: %q", errText)
	}
}

func TestClosePosition(t *testing.T) {
	ex := withPositions(newFake().tradeKey())
	ex, do := tradingSession(t, ex, Options{})
	r, errText := do("close_position", map[string]any{"instrument": "BTC-USDT-SWAP", "cancel_pending_close_orders": true})
	if errText != "" {
		t.Fatal(errText)
	}
	if req := ex.closed[0]; req.InstID != "BTC-USDT-SWAP" || req.MgnMode != "isolated" || req.PosSide != "" || !req.AutoCxl || !strings.HasPrefix(req.ClOrdID, "mcp") {
		t.Fatalf("close request %+v", req)
	}
	if r.Action != "closing" || r.LimitApplies || *r.EstimatedValueUSDT != "980" {
		t.Fatalf("result %+v", r)
	}
	if _, errText := do("close_position", map[string]any{"instrument": "BTC-USDT"}); !strings.Contains(errText, "place_order") {
		t.Fatalf("close a spot pair: %q", errText)
	}
	if _, errText := do("close_position", map[string]any{"instrument": "BTC-USDT-SWAP", "margin_mode": "cross"}); !strings.Contains(errText, "no open BTC-USDT-SWAP position matches") {
		t.Fatalf("filter mismatch: %q", errText)
	}
	// Two positions on one instrument need a choice.
	ex.positions = append(ex.positions, okx.Position{InstType: okx.InstSwap, InstID: "BTC-USDT-SWAP", MgnMode: "cross", PosSide: "net", Pos: "2", MarkPx: "98000"})
	if _, errText := do("close_position", map[string]any{"instrument": "BTC-USDT-SWAP"}); !strings.Contains(errText, "several") {
		t.Fatalf("ambiguous close: %q", errText)
	}
	if len(ex.closed) != 1 {
		t.Fatalf("closes sent: %+v", ex.closed)
	}
}

func TestUnknownCloseOutcome(t *testing.T) {
	ex := withPositions(newFake().tradeKey())
	ex.writeErr = &okx.APIError{Path: "/api/v5/trade/close-position", Status: 400, Code: "50004"}
	ex, do := tradingSession(t, ex, Options{})
	_, errText := do("close_position", map[string]any{"instrument": "ETH-USDT-SWAP"})
	if !strings.Contains(errText, "could not confirm") || !strings.Contains(errText, ex.closed[0].ClOrdID) {
		t.Fatalf("got %q", errText)
	}
}

func TestDemoTradingIsLabelled(t *testing.T) {
	_, do := tradingSession(t, newFake().tradeKey(), Options{Demo: true})
	r, errText := do("place_order", map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000"})
	if errText != "" || !r.DemoTrading {
		t.Fatalf("demo result %+v %s", r, errText)
	}
}
