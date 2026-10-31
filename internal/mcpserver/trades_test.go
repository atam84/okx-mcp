package mcpserver

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"ro-binance-mcp/internal/binance"
)

// The base fake has no trades; tradeFake serves them and records queries.
func (f *fakeExchange) SpotTrades(context.Context, binance.TradeQuery) ([]binance.SpotTrade, error) {
	f.count("SpotTrades")
	return nil, nil
}

func (f *fakeExchange) FuturesTrades(context.Context, binance.TradeQuery) ([]binance.FuturesTrade, error) {
	f.count("FuturesTrades")
	return nil, nil
}

type tradeFake struct {
	*fakeExchange
	qmu     sync.Mutex
	queries []binance.TradeQuery
	spot    func(binance.TradeQuery) []binance.SpotTrade
	futures func(binance.TradeQuery) []binance.FuturesTrade
}

func (f *tradeFake) record(q binance.TradeQuery) {
	f.qmu.Lock()
	defer f.qmu.Unlock()
	f.queries = append(f.queries, q)
}

func (f *tradeFake) SpotTrades(_ context.Context, q binance.TradeQuery) ([]binance.SpotTrade, error) {
	f.record(q)
	if f.spot == nil {
		return nil, nil
	}
	return f.spot(q), nil
}

func (f *tradeFake) FuturesTrades(_ context.Context, q binance.TradeQuery) ([]binance.FuturesTrade, error) {
	f.record(q)
	if f.futures == nil {
		return nil, nil
	}
	return f.futures(q), nil
}

var tradeNow = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

func ms(t time.Time) binance.Text { return binance.Text(strconv.FormatInt(t.UnixMilli(), 10)) }

func sampleSpotTrades(binance.TradeQuery) []binance.SpotTrade {
	return []binance.SpotTrade{
		{Symbol: "BTCUSDT", ID: "1", OrderID: "11", Price: "90000", Qty: "0.1", QuoteQty: "9000", Commission: "0.0001",
			CommissionAsset: "BTC", Time: ms(tradeNow.Add(-3 * time.Hour)), IsBuyer: "true", IsMaker: "true"},
		{Symbol: "BTCUSDT", ID: "2", OrderID: "12", Price: "100000", Qty: "0.3", QuoteQty: "30000", Commission: "0.0003",
			CommissionAsset: "BTC", Time: ms(tradeNow.Add(-2 * time.Hour)), IsBuyer: "true", IsMaker: "false"},
		{Symbol: "BTCUSDT", ID: "3", OrderID: "13", Price: "110000", Qty: "0.2", QuoteQty: "22000", Commission: "22",
			CommissionAsset: "USDT", Time: ms(tradeNow.Add(-1 * time.Hour)), IsBuyer: "false", IsMaker: "false"},
	}
}

func TestTradeHistoryRecentSpotTrades(t *testing.T) {
	ex := &tradeFake{fakeExchange: newFake(), spot: sampleSpotTrades}
	cs := connect(t, ex, Options{Now: func() time.Time { return tradeNow }})
	h, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"symbol": " btcusdt "})
	if errText != "" {
		t.Fatal(errText)
	}
	if len(ex.queries) != 1 || ex.queries[0] != (binance.TradeQuery{Symbol: "BTCUSDT", Limit: defaultTradeLimit}) {
		t.Fatalf("queries %+v", ex.queries)
	}
	if h.Market != "spot" || h.BaseAsset != "BTC" || h.QuoteAsset != "USDT" || h.Period != "most recent trades" || h.Incomplete {
		t.Fatalf("header %+v", h)
	}
	if h.TradesFound != 3 || h.TradesListed != 3 || h.Trades[0].TradeID != "3" || h.Trades[2].TradeID != "1" {
		t.Fatalf("trades not listed newest first: %+v", h.Trades)
	}
	if h.Trades[0].Side != "SELL" || h.Trades[1].Side != "BUY" || !h.Trades[2].Maker {
		t.Fatalf("side/maker wrong: %+v", h.Trades)
	}
	s := h.Summary
	if s.Buys != 2 || s.Sells != 1 || s.BoughtQuantity != "0.4" || s.SpentQuote != "39000" || s.ReceivedQuote != "22000" {
		t.Fatalf("summary totals %+v", s)
	}
	if *s.AvgBuyPrice != "97500" || *s.AvgSellPrice != "110000" {
		t.Fatalf("average prices %s / %s", *s.AvgBuyPrice, *s.AvgSellPrice)
	}
	if len(s.Fees) != 2 || s.Fees[0] != (AssetAmount{"BTC", "0.0004"}) || s.Fees[1] != (AssetAmount{"USDT", "22"}) {
		t.Fatalf("fees %+v", s.Fees)
	}
	if s.RealizedPnL != nil || s.LastTradeAt != h.Trades[0].Time || s.FirstTradeAt != h.Trades[2].Time {
		t.Fatalf("summary %+v", s)
	}
}

func TestTradeHistorySpotPeriodIsSplitIntoDays(t *testing.T) {
	busyDay := time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)
	ex := &tradeFake{fakeExchange: newFake(), spot: func(q binance.TradeQuery) []binance.SpotTrade {
		if !q.Start.Equal(busyDay) {
			return nil
		}
		trades := make([]binance.SpotTrade, binanceTradePage)
		for i := range trades {
			trades[i] = binance.SpotTrade{ID: binance.Text(strconv.Itoa(i)), Price: "1", Qty: "1", QuoteQty: "1",
				Commission: "0", CommissionAsset: "BNB", Time: ms(busyDay.Add(time.Duration(i) * time.Second)), IsBuyer: "true"}
		}
		return trades
	}}
	cs := connect(t, ex, Options{Now: func() time.Time { return tradeNow }})
	h, errText := call[TradeHistory](t, cs, "get_trade_history",
		map[string]any{"symbol": "BTCUSDT", "start_date": "2026-10-01", "end_date": "2026-10-03", "limit": 5})
	if errText != "" {
		t.Fatal(errText)
	}
	start, end := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 10, 3, 23, 59, 59, 999e6, time.UTC)
	if len(ex.queries) != 3 || !ex.queries[0].End.Equal(end) || !ex.queries[2].Start.Equal(start) {
		t.Fatalf("expected 3 daily windows from %s to %s, got %+v", start, end, ex.queries)
	}
	for i, q := range ex.queries {
		if q.End.Sub(q.Start) >= spotTradeWindow || q.Limit != binanceTradePage {
			t.Errorf("window %d too long or wrong page size: %+v", i, q)
		}
		if i > 0 && !ex.queries[i-1].Start.Equal(q.End.Add(time.Millisecond)) {
			t.Errorf("windows %d and %d overlap or leave a gap", i-1, i)
		}
	}
	if !h.Incomplete || h.TradesFound != binanceTradePage || h.TradesListed != 5 || h.Summary.Trades != binanceTradePage {
		t.Fatalf("incomplete/limit handling: incomplete=%v found=%d listed=%d", h.Incomplete, h.TradesFound, h.TradesListed)
	}
}

func TestTradeHistoryFutures(t *testing.T) {
	openedAt := tradeNow.Add(-48 * time.Hour)
	ex := &tradeFake{fakeExchange: newFake(), futures: func(q binance.TradeQuery) []binance.FuturesTrade {
		if !q.Start.IsZero() && (openedAt.Before(q.Start) || openedAt.After(q.End)) {
			return nil
		}
		return []binance.FuturesTrade{
			{Symbol: "ETHUSDT", ID: "7", Side: "SELL", PositionSide: "BOTH", Price: "2500", Qty: "1", QuoteQty: "2500",
				RealizedPnl: "0", MarginAsset: "USDT", Commission: "0.5", CommissionAsset: "USDT", Time: ms(openedAt)},
			{Symbol: "ETHUSDT", ID: "8", Side: "BUY", PositionSide: "BOTH", Price: "2375", Qty: "1", QuoteQty: "2375",
				RealizedPnl: "125", MarginAsset: "USDT", Commission: "0.4", CommissionAsset: "USDT", Time: ms(openedAt.Add(time.Hour)), Maker: "true"},
		}
	}}
	cs := connect(t, ex, Options{Now: func() time.Time { return tradeNow }})

	// No period: Binance's own default of 7 days applies.
	h, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"symbol": "ETHUSDT", "market": "futures"})
	if errText != "" {
		t.Fatal(errText)
	}
	if h.Period != "last 7 days (Binance's default)" || len(ex.queries) != 1 || !ex.queries[0].Start.IsZero() {
		t.Fatalf("default period %q, queries %+v", h.Period, ex.queries)
	}
	if s := h.Summary; len(s.RealizedPnL) != 1 || s.RealizedPnL[0] != (AssetAmount{"USDT", "125"}) || s.Fees[0] != (AssetAmount{"USDT", "0.9"}) {
		t.Fatalf("futures summary %+v", s)
	}
	if h.Trades[0].RealizedPnL != "125" || h.Trades[0].PositionSide != "BOTH" || h.BaseAsset != "" {
		t.Fatalf("futures trade view %+v", h.Trades[0])
	}

	// A period older than Binance keeps is clamped to 3 months, in 7-day windows.
	ex.queries = nil
	h, errText = call[TradeHistory](t, cs, "get_trade_history", map[string]any{"symbol": "ETHUSDT", "market": "futures", "start_date": "2026-01-01"})
	if errText != "" {
		t.Fatal(errText)
	}
	retained := tradeNow.AddDate(0, -3, 0)
	last := ex.queries[len(ex.queries)-1]
	if !ex.queries[0].End.Equal(tradeNow) || !last.Start.Equal(retained) || len(h.Notes) != 1 || !strings.Contains(h.Notes[0], "3 months") {
		t.Fatalf("retention clamp: first %+v last %+v notes %v", ex.queries[0], last, h.Notes)
	}
	for _, q := range ex.queries {
		if q.End.Sub(q.Start) >= futuresTradeWindow {
			t.Errorf("futures window too long: %+v", q)
		}
	}
	if h.TradesFound != 2 {
		t.Fatalf("trades found once per window: %d", h.TradesFound)
	}

	if _, errText := call[TradeHistory](t, cs, "get_trade_history",
		map[string]any{"symbol": "ETHUSDT", "market": "futures", "start_date": "2026-01-01", "end_date": "2026-02-01"}); !strings.Contains(errText, "3 months") {
		t.Fatalf("period older than retention: %q", errText)
	}
}

func TestTradeHistoryRejectsBadInput(t *testing.T) {
	ex := &tradeFake{fakeExchange: newFake(), spot: sampleSpotTrades}
	cs := connect(t, ex, Options{Now: func() time.Time { return tradeNow }})
	for _, args := range []map[string]any{
		{"symbol": ""},
		{"symbol": "BTC/USDT"},
		{"symbol": "BTCUSDT", "market": "margin"},
		{"symbol": "BTCUSDT", "limit": 501},
		{"symbol": "BTCUSDT", "limit": -1},
		{"symbol": "BTCUSDT", "end_date": "2026-10-01"},
		{"symbol": "BTCUSDT", "start_date": "yesterday"},
		{"symbol": "BTCUSDT", "start_date": "2026-10-10", "end_date": "2026-10-01"},
		{"symbol": "BTCUSDT", "start_date": "2026-11-05"},
		{"symbol": "BTCUSDT", "start_date": "2026-09-01", "end_date": "2026-10-31"},
	} {
		if _, errText := call[TradeHistory](t, cs, "get_trade_history", args); errText == "" {
			t.Errorf("accepted %v", args)
		}
	}
	if ex.callCount("APIRestrictions") != 0 || len(ex.queries) != 0 {
		t.Fatalf("invalid input reached Binance: %v %v", ex.calls, ex.queries)
	}
}

func TestTradeHistoryRefusesWriteEnabledKey(t *testing.T) {
	ex := &tradeFake{fakeExchange: newFake(), spot: sampleSpotTrades}
	ex.perms = binance.KeyPermissions{ReadingEnabled: true, BlockingPermissions: []string{"enableFutures"}, Summary: "write permissions enabled (enableFutures)"}
	cs := connect(t, ex, Options{})
	if _, errText := call[TradeHistory](t, cs, "get_trade_history", map[string]any{"symbol": "BTCUSDT"}); !strings.Contains(errText, "refusing") {
		t.Fatalf("expected refusal, got %q", errText)
	}
	if len(ex.queries) != 0 {
		t.Fatal("trades read with a write-enabled key")
	}
}

func TestTradeHistoryHideAmounts(t *testing.T) {
	ex := &tradeFake{fakeExchange: newFake(), spot: sampleSpotTrades}
	cs := connect(t, ex, Options{HideAmounts: true, Now: func() time.Time { return tradeNow }})
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "get_trade_history", Arguments: map[string]any{"symbol": "BTCUSDT"}})
	if err != nil || res.IsError {
		t.Fatalf("call failed: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res)
	structured, _ := json.Marshal(res.StructuredContent)
	for _, leak := range []string{`"quantity"`, `"quote_quantity"`, `"fee":`, `"spent_quote"`, `"bought_quantity"`} {
		if strings.Contains(string(structured), leak) || strings.Contains(string(raw), strings.ReplaceAll(leak, `"`, `\"`)) {
			t.Fatalf("%s visible with HideAmounts: %s", leak, raw)
		}
	}
	for _, amount := range []string{"39000", "0.0004"} {
		if strings.Contains(string(raw), amount) {
			t.Fatalf("amount %s visible with HideAmounts: %s", amount, raw)
		}
	}
	if !strings.Contains(string(raw), "avg_buy_price") || !strings.Contains(string(raw), "97500") {
		t.Fatalf("average prices missing: %s", raw)
	}
}
