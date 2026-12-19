package mcpserver

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"okx-mcp/internal/okx"
)

func withOrders(f *fakeExchange) *fakeExchange {
	f.orders = []okx.Order{
		// Limit buy 5% under a 100000 market, a quarter filled.
		{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "1", Side: "buy", OrdType: "limit", State: "partially_filled",
			TdMode: "cash", Px: "95000", Sz: "0.002", AccFillSz: "0.0005", Fee: "-0.0000005", FeeCcy: "BTC", CTime: "1761900000000"},
		// Limit buy of 2 contracts (0.2 ETH) under a 2300 market, with an attached TP/SL.
		{InstType: okx.InstSwap, InstID: "ETH-USDT-SWAP", OrdID: "2", Side: "buy", PosSide: "net", OrdType: "limit", State: "live",
			TdMode: "cross", Px: "2200", Sz: "2", AccFillSz: "0", CTime: "1761950000000",
			AttachAlgoOrds: []okx.AttachedAlgo{{TpTriggerPx: "2500", TpOrdPx: "-1", SlTriggerPx: "2100", SlOrdPx: "-1"}}},
	}
	f.algo["conditional,oco"] = []okx.AlgoOrder{{InstType: okx.InstSwap, InstID: "ETH-USDT-SWAP", AlgoID: "3", OrdType: "conditional",
		Side: "buy", PosSide: "net", TdMode: "cross", State: "live", CloseFraction: "1", SlTriggerPx: "2600", SlOrdPx: "-1",
		SlTriggerPxType: "mark", ReduceOnly: "true", CTime: "1761960000000"}}
	f.algo["move_order_stop"] = []okx.AlgoOrder{{InstType: okx.InstSpot, InstID: "BTC-USDT", AlgoID: "4", OrdType: "move_order_stop",
		Side: "sell", State: "live", Sz: "0.01", CallbackRatio: "0.05", ActivePx: "105000", MoveTriggerPx: "", CTime: "1761960000000"}}
	return f
}

func findOrder(t *testing.T, orders []OrderView, id string) OrderView {
	t.Helper()
	for _, o := range orders {
		if o.OrderID == id {
			return o
		}
	}
	t.Fatalf("order %s missing from %+v", id, orders)
	return OrderView{}
}

func TestOpenOrdersRegularAndAlgo(t *testing.T) {
	ex := withOrders(newFake())
	cs := connect(t, ex, Options{})
	out, errText := call[OpenOrders](t, cs, "get_open_orders", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if out.Count != 4 || len(out.Warnings) != 0 || ex.callCount("PendingAlgoOrders") != len(okx.AlgoOrderTypes) {
		t.Fatalf("orders %+v calls %v", out, ex.calls)
	}
	spot := findOrder(t, out.Orders, "1")
	if spot.Kind != "order" || spot.SizeUnit != "base" || *spot.MarketPrice != "100000" || *spot.DistancePct != "-5" ||
		*spot.FilledPct != "25" || *spot.ValueUSDT != "142.5" || spot.Fee != "0.0000005" || spot.CreatedAt != "2025-10-31T08:40:00Z" {
		t.Fatalf("spot order %+v", spot)
	}
	swap := findOrder(t, out.Orders, "2")
	if swap.SizeUnit != "contracts" || *swap.ValueUSDT != "440" || *swap.DistancePct != "-4.35" || swap.TakeProfit != "2500" ||
		swap.StopLossPrice != "-1" || *swap.TakeProfitPct != "8.7" || *swap.StopLossPct != "-8.7" {
		t.Fatalf("swap order %+v", swap)
	}
	sl := findOrder(t, out.Orders, "3")
	if sl.Kind != "algo" || !sl.ClosePosition || !sl.ReduceOnly || sl.StopLoss != "2600" || *sl.StopLossPct != "13.04" ||
		*sl.DistancePct != "13.04" || sl.ValueUSDT != nil {
		t.Fatalf("stop-loss %+v", sl)
	}
	trailing := findOrder(t, out.Orders, "4")
	if trailing.CallbackRatio != "0.05" || trailing.ActivePrice != "105000" || *trailing.ValueUSDT != "1000" {
		t.Fatalf("trailing stop %+v", trailing)
	}
	// Only regular orders count towards the total still to fill.
	if out.TotalRemainingUSDT != "582.5" {
		t.Fatalf("total %s", out.TotalRemainingUSDT)
	}
}

func TestAlgoOrderFailureIsAWarning(t *testing.T) {
	ex := withOrders(newFake())
	ex.algoErr = errors.New("HTTP 200, OKX error code 50026")
	cs := connect(t, ex, Options{})
	out, errText := call[OpenOrders](t, cs, "get_open_orders", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if out.Count != 3 || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "conditional,oco") {
		t.Fatalf("expected the other orders with a warning: %+v", out)
	}
}

func TestOpenOrdersArePaged(t *testing.T) {
	ex := newFake()
	for i := 0; i < okx.PageSize+20; i++ {
		ex.orders = append(ex.orders, okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: strconv.Itoa(1000 - i), Side: "buy",
			OrdType: "limit", State: "live", Px: "90000", Sz: "0.0001"})
	}
	cs := connect(t, ex, Options{})
	out, errText := call[OpenOrders](t, cs, "get_open_orders", nil)
	if errText != "" || out.Count != okx.PageSize+20 || ex.callCount("PendingOrders") != 2 {
		t.Fatalf("count %d, calls %v, %s", out.Count, ex.calls, errText)
	}
}

func withPositions(f *fakeExchange) *fakeExchange {
	f.positions = []okx.Position{
		// Short 5 contracts (0.5 ETH): entry 2400, mark 2300 (in its favour), liquidation 2900 above.
		{InstType: okx.InstSwap, InstID: "ETH-USDT-SWAP", MgnMode: "cross", PosSide: "net", Pos: "-5", AvgPx: "2400", MarkPx: "2300",
			LiqPx: "2900", Upl: "50", UplRatio: "0.4348", Lever: "10", Imr: "115", Mmr: "5.75", NotionalUsd: "1150", Ccy: "USDT", Adl: "2",
			CTime: "1761900000000"},
		// Long 1 contract (0.01 BTC), isolated: entry 100000, mark 98000, liquidation 90000.
		{InstType: okx.InstSwap, InstID: "BTC-USDT-SWAP", MgnMode: "isolated", PosSide: "net", Pos: "1", AvgPx: "100000", MarkPx: "98000",
			LiqPx: "90000", Upl: "-20", UplRatio: "-0.4082", Lever: "20", Margin: "49", Ccy: "USDT", Adl: "1", RealizedPnl: "-0.5", FundingFee: "-0.1"},
		// Closed: no size.
		{InstType: okx.InstSwap, InstID: "SOL-USDT-SWAP", MgnMode: "cross", PosSide: "net", Pos: "0", MarkPx: "150"},
	}
	f.balance.AdjEq, f.balance.Imr, f.balance.Mmr, f.balance.MgnRatio = "24000", "164", "9", "2666.67"
	return f
}

func TestPositions(t *testing.T) {
	ex := withOrders(withPositions(newFake()))
	cs := connect(t, ex, Options{})
	out, errText := call[PositionsOverview](t, cs, "get_positions", nil)
	if errText != "" {
		t.Fatal(errText)
	}
	if out.AccountMode != "futures" || out.PositionMode != "net" || *out.Account.MarginRatio != "2666.67" || out.Account.TotalEquityUSD != "25000" ||
		len(out.Warnings) != 0 || len(out.Positions) != 2 {
		t.Fatalf("overview %+v", out)
	}
	long, short := out.Positions[0], out.Positions[1]
	if long.Instrument != "BTC-USDT-SWAP" || long.Direction != "LONG" || long.MarginMode != "isolated" || long.Contracts != "1" ||
		long.Size != "0.01" || long.SizeAsset != "BTC" || *long.PriceMovePct != "-2" || *long.LiquidationDistancePct != "8.16" ||
		long.Margin != "49" || *long.PnLPctOfMargin != "-40.82" || long.RealizedPnL != "-0.5" {
		t.Fatalf("long %+v", long)
	}
	if short.Direction != "SHORT" || short.Size != "0.5" || short.Contracts != "5" || *short.PriceMovePct != "4.17" ||
		*short.LiquidationDistancePct != "26.09" || short.Margin != "115" || *short.PnLPctOfMargin != "43.48" || short.ADLRank != "2" {
		t.Fatalf("short %+v", short)
	}
	// Spot orders are left out; swap orders and their stop-loss stay.
	if len(out.OpenOrders) != 2 || out.OpenOrders[0].InstrumentType != okx.InstSwap || out.OpenOrders[1].InstrumentType != okx.InstSwap {
		t.Fatalf("open orders %+v", out.OpenOrders)
	}
}

func TestHideAmountsOnOrdersAndPositions(t *testing.T) {
	cs := connect(t, withOrders(withPositions(newFake())), Options{HideAmounts: true})
	for _, tool := range []string{"get_open_orders", "get_positions"} {
		out := raw(t, cs, tool, nil)
		for _, leak := range []string{"0.002", "142.5", "582.5", `"440"`, `"1150"`, `"0.5"`, `"115"`, `"-20"`, "25000", "24000"} {
			if strings.Contains(out, leak) {
				t.Fatalf("%s: amount %s visible with HideAmounts: %s", tool, leak, out)
			}
		}
		if !strings.Contains(out, "distance") {
			t.Fatalf("%s: distances missing: %s", tool, out)
		}
	}
}
