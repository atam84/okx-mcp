package mcpserver

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func spotFills(okx.FillQuery) []okx.Fill {
	return []okx.Fill{
		{InstType: okx.InstSpot, InstID: "BTC-USDT", TradeID: "1", OrdID: "11", BillID: "101", Side: "buy", FillPx: "90000", FillSz: "0.1",
			Fee: "-0.0001", FeeCcy: "BTC", ExecType: "M", Ts: ms(testNow.Add(-3 * time.Hour))},
		{InstType: okx.InstSpot, InstID: "BTC-USDT", TradeID: "2", OrdID: "12", BillID: "102", Side: "buy", FillPx: "100000", FillSz: "0.3",
			Fee: "-0.0003", FeeCcy: "BTC", ExecType: "T", Ts: ms(testNow.Add(-2 * time.Hour))},
		{InstType: okx.InstSpot, InstID: "BTC-USDT", TradeID: "3", OrdID: "13", BillID: "103", Side: "sell", FillPx: "110000", FillSz: "0.2",
			Fee: "-22", FeeCcy: "USDT", ExecType: "T", Ts: ms(testNow.Add(-1 * time.Hour))},
	}
}

func TestTradeHistoryRecentSpotTrades(t *testing.T) {
	ex := newFake()
	ex.fills = spotFills
	cs := connect(t, ex, Options{})
	h, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"instrument": " btc-usdt "})
	if errText != "" {
		t.Fatal(errText)
	}
	if len(ex.fillQueries) != 1 || ex.fillQueries[0] != (okx.FillQuery{InstType: okx.InstSpot, InstID: "BTC-USDT"}) {
		t.Fatalf("queries %+v", ex.fillQueries)
	}
	if h.Market != "spot" || h.Period != "most recent trades" || h.TradesFound != 3 || h.Incomplete || len(h.Notes) != 0 {
		t.Fatalf("history %+v", h)
	}
	newest := h.Trades[0]
	if newest.TradeID != "3" || newest.Side != "sell" || newest.QuoteQuantity != "22000" || newest.Fee != "22" || newest.Maker {
		t.Fatalf("newest trade %+v", newest)
	}
	if !h.Trades[2].Maker {
		t.Fatal("maker flag lost")
	}
	sum := h.Summaries[0]
	// Bought 0.4 BTC for 39000 USDT, sold 0.2 for 22000.
	if sum.Instrument != "BTC-USDT" || sum.BaseAsset != "BTC" || sum.QuoteAsset != "USDT" || sum.Buys != 2 || sum.Sells != 1 ||
		sum.BoughtQuantity != "0.4" || sum.SpentQuote != "39000" || *sum.AvgBuyPrice != "97500" || *sum.AvgSellPrice != "110000" ||
		sum.FirstTradeAt != h.Trades[2].Time || sum.LastTradeAt != newest.Time {
		t.Fatalf("summary %+v", sum)
	}
	if len(sum.Fees) != 2 || sum.Fees[0] != (AssetAmount{"BTC", "0.0004"}) || sum.Fees[1] != (AssetAmount{"USDT", "22"}) {
		t.Fatalf("fees %+v", sum.Fees)
	}
}

func TestTradeHistorySwapUsesContractValue(t *testing.T) {
	ex := newFake()
	ex.fills = func(okx.FillQuery) []okx.Fill {
		return []okx.Fill{
			{InstType: okx.InstSwap, InstID: "BTC-USDT-SWAP", TradeID: "2", OrdID: "22", BillID: "202", Side: "sell", PosSide: "net",
				FillPx: "102000", FillSz: "3", FillPnl: "60", Fee: "-1.53", FeeCcy: "USDT", Ts: ms(testNow.Add(-time.Hour))},
			{InstType: okx.InstSwap, InstID: "BTC-USDT-SWAP", TradeID: "1", OrdID: "21", BillID: "201", Side: "buy", PosSide: "net",
				FillPx: "100000", FillSz: "3", Fee: "0.3", FeeCcy: "USDT", Ts: ms(testNow.Add(-2 * time.Hour))},
		}
	}
	cs := connect(t, ex, Options{})
	h, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"instrument": "BTC-USDT-SWAP"})
	if errText != "" {
		t.Fatal(errText)
	}
	if h.Market != "swap" || ex.fillQueries[0].InstType != okx.InstSwap {
		t.Fatalf("market %s, queries %+v", h.Market, ex.fillQueries)
	}
	// 3 contracts of 0.01 BTC.
	sell := h.Trades[0]
	if sell.Contracts != "3" || sell.Quantity != "0.03" || sell.QuoteQuantity != "3060" || sell.RealizedPnL != "60" || sell.Fee != "1.53" {
		t.Fatalf("sell %+v", sell)
	}
	// A maker rebate is a negative fee.
	if h.Trades[1].Fee != "-0.3" {
		t.Fatalf("rebate %+v", h.Trades[1])
	}
	sum := h.Summaries[0]
	if sum.BaseAsset != "BTC" || sum.QuoteAsset != "USDT" || sum.Fees[0].Amount != "1.23" || len(sum.RealizedPnL) != 1 ||
		sum.RealizedPnL[0] != (AssetAmount{"USDT", "60"}) {
		t.Fatalf("summary %+v", sum)
	}
}

func pageOfFills(n, firstBill int, at time.Time) []okx.Fill {
	out := make([]okx.Fill, n)
	for i := range out {
		bill := firstBill - i
		out[i] = okx.Fill{InstType: okx.InstSpot, InstID: "ETH-BTC", TradeID: strconv.Itoa(bill), OrdID: "1", BillID: strconv.Itoa(bill),
			Side: "buy", FillPx: "0.05", FillSz: "1", Ts: ms(at.Add(-time.Duration(i) * time.Minute))}
	}
	return out
}

func TestTradeHistoryPeriodIsPaged(t *testing.T) {
	ex := newFake()
	ex.fills = func(q okx.FillQuery) []okx.Fill {
		if q.After == "" {
			return pageOfFills(okx.PageSize, 1000, testNow.Add(-time.Hour))
		}
		return pageOfFills(30, 900, testNow.Add(-5*time.Hour))
	}
	cs := connect(t, ex, Options{})
	h, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"market": "spot",
		"start_date": "2026-10-01", "end_date": "2026-10-31", "limit": 5})
	if errText != "" {
		t.Fatal(errText)
	}
	want := okx.FillQuery{InstType: okx.InstSpot, Begin: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), End: testNow}
	if len(ex.fillQueries) != 2 || ex.fillQueries[0] != want || ex.fillQueries[1].After != "901" {
		t.Fatalf("queries %+v", ex.fillQueries)
	}
	if h.TradesFound != 130 || h.TradesListed != 5 || h.Incomplete || h.Summaries[0].Trades != 130 ||
		h.Period != "2026-10-01T00:00:00Z to 2026-10-31T12:00:00Z" {
		t.Fatalf("history %+v", h)
	}
}

func TestTradeHistoryStopsAtTheReadLimit(t *testing.T) {
	ex := newFake()
	ex.fills = func(okx.FillQuery) []okx.Fill { return pageOfFills(okx.PageSize, 1000, testNow.Add(-time.Hour)) }
	cs := connect(t, ex, Options{})
	h, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"instrument": "ETH-BTC", "start_date": "2026-10-01"})
	if errText != "" {
		t.Fatal(errText)
	}
	if !h.Incomplete || len(ex.fillQueries) != maxFillPages {
		t.Fatalf("incomplete=%v after %d requests", h.Incomplete, len(ex.fillQueries))
	}

	// Without a period, one page of the listing size is enough.
	ex.fillQueries = nil
	recent, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"instrument": "ETH-BTC"})
	if errText != "" || len(ex.fillQueries) != 1 || recent.Incomplete || !strings.Contains(strings.Join(recent.Notes, " "), "older trades exist") {
		t.Fatalf("recent %+v queries %d %s", recent, len(ex.fillQueries), errText)
	}
}

func TestTradeHistoryKeepsToThreeMonths(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{})
	h, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"start_date": "2026-01-01"})
	if errText != "" {
		t.Fatal(errText)
	}
	if !ex.fillQueries[0].Begin.Equal(testNow.AddDate(0, -3, 0)) || !strings.Contains(strings.Join(h.Notes, " "), "3 months") {
		t.Fatalf("start not moved to the retention limit: %+v %v", ex.fillQueries, h.Notes)
	}
	if _, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"start_date": "2026-01-01", "end_date": "2026-02-01"}); !strings.Contains(errText, "3 months") {
		t.Fatalf("a period older than OKX keeps: %q", errText)
	}
}

func TestTradeHistoryRejectsBadInput(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{})
	for _, args := range []map[string]any{
		{"instrument": "BTC/USDT"},
		{"market": "perp"},
		{"limit": 501},
		{"end_date": "2026-10-01"},
		{"start_date": "yesterday"},
		{"start_date": "2026-10-31T13:00:00Z", "end_date": "2026-10-30"},
	} {
		if _, errText := call[TradeHistory](t, cs, "get_trade_history", args); errText == "" {
			t.Errorf("accepted %v", args)
		}
	}
	if ex.callCount("AccountConfig") != 0 || ex.callCount("Fills") != 0 {
		t.Fatalf("invalid input reached OKX: %v", ex.calls)
	}
}
