package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func TestScanSpotLiquidityReference(t *testing.T) {
	// Prices and sizes from examples/scalping/tickers.json. Use a synthetic common
	// clock to test the filters independently of the historical capture times.
	const quotes = `[
		{"instType":"SPOT","instId":"BTC-USDT","bidPx":"45609.6","askPx":"45609.7","bidSz":"0.1305","askSz":"0.55722951","volCcy24h":"500419849.36437219"},
		{"instType":"SPOT","instId":"ETH-USDT","bidPx":"1495.78","askPx":"1495.79","bidSz":"9.704839","askSz":"0.61136","volCcy24h":"208748066.3209948"},
		{"instType":"SPOT","instId":"SOL-USDT","bidPx":"57.42","askPx":"57.43","bidSz":"104.549428","askSz":"108.475146","volCcy24h":"56500839.81103865"}
	]`
	for _, trading := range []bool{false, true} {
		ex := newFake()
		var tickers []okx.Ticker
		if err := json.Unmarshal([]byte(quotes), &tickers); err != nil {
			t.Fatal(err)
		}
		ex.instruments[okx.InstSpot] = nil
		for i := range tickers {
			tickers[i].Ts = ms(testNow.Add(-time.Duration(i+1) * time.Millisecond))
			ex.instruments[okx.InstSpot] = append(ex.instruments[okx.InstSpot], inst(okx.InstSpot, tickers[i].InstID))
		}
		ex.tickers[okx.InstSpot] = tickers
		cs := connect(t, ex, Options{CredentialsErr: errors.New("no key"), Trading: trading})
		for _, tc := range []struct {
			size, min string
			passed    int
			status    []string
		}{
			{"100", "500", 3, []string{"passed", "passed", "passed"}},
			{"", "2500", 2, []string{"rejected", "passed", "passed"}},
			{"2000", "10000", 0, []string{"rejected", "rejected", "rejected"}},
		} {
			args := map[string]any{"pairs": []string{" eth-usdt ", "SOL-USDT", "BTC-USDT"}}
			if tc.size != "" {
				args["size_usdt"] = tc.size
			}
			scan, errText := call[LiquidityScan](t, cs, "scan_spot_liquidity", args)
			if errText != "" || scan.Evaluated != 3 || scan.Passed != tc.passed || len(scan.Results) != 3 ||
				scan.MinLevelUSDT != tc.min || scan.MinVolume24hUSDT != "50000000" || scan.MaxSpreadBps != "2" || !scan.GeneratedAt.Equal(testNow) {
				t.Fatalf("trading=%v size=%q: %+v %s", trading, tc.size, scan, errText)
			}
			for i, want := range []struct{ id, spread, level string }{
				{"ETH-USDT", "0.06685453", "914.4661744"},
				{"SOL-USDT", "1.74140183", "6003.22815576"},
				{"BTC-USDT", "0.02192518", "5952.0528"},
			} {
				row := scan.Results[i]
				if row.Instrument != want.id || row.Status != tc.status[i] || row.SpreadBps != want.spread ||
					row.LevelUSDT != want.level || row.ObservedAt == nil || ms(*row.ObservedAt) != tickers[(i+1)%3].Ts {
					t.Fatalf("size=%q: %+v", tc.size, row)
				}
				if (row.Status == "rejected" && !slices.Equal(row.Reasons, []string{"insufficient_level"})) ||
					(row.Status == "passed" && len(row.Reasons) != 0) {
					t.Errorf("unexpected reasons: %+v", row)
				}
			}
		}
		if !maps.Equal(ex.calls, map[string]int{"Instruments SPOT": 3, "Tickers SPOT": 3}) || ex.writes() != 0 {
			t.Fatalf("expected only two public calls per scan: %v", ex.calls)
		}
	}
}

func boundaryTicker() okx.Ticker {
	return okx.Ticker{InstType: okx.InstSpot, InstID: "BTC-USDT", BidPx: "9999", AskPx: "10001", AskSz: "1", BidSz: "1",
		VolCcy24h: "50000000", Vol24h: "1", Ts: ms(testNow)}
}

func TestScanSpotLiquidityExactThresholds(t *testing.T) {
	ex := newFake()
	ex.tickers[okx.InstSpot] = []okx.Ticker{boundaryTicker()}
	cs := connect(t, ex, Options{})
	args := map[string]any{"pairs": []string{"BTC-USDT"}, "size_usdt": "1999.8"}
	scan, errText := call[LiquidityScan](t, cs, "scan_spot_liquidity", args)
	if errText != "" || scan.Passed != 1 || scan.Results[0].SpreadBps != "2" || scan.Results[0].LevelUSDT != "9999" {
		t.Fatalf("equality must pass all filters: %+v %s", scan, errText)
	}
	args["size_usdt"] = "1999.8000000000000001"
	args["min_volume_24h_usdt"] = "50000000.0000000001"
	args["max_spread_bps"] = "1.9999999999999999"
	scan, errText = call[LiquidityScan](t, cs, "scan_spot_liquidity", args)
	if errText != "" || scan.Passed != 0 || scan.Evaluated != 1 || !slices.Equal(scan.Results[0].Reasons, []string{"low_volume", "wide_spread", "insufficient_level"}) {
		t.Fatalf("thresholds must use unrounded values: %+v %s", scan, errText)
	}
}

func TestScanSpotLiquidityUnavailable(t *testing.T) {
	for _, tc := range []struct {
		reason string
		mutate func(*okx.Instrument, *okx.Ticker)
	}{
		{"missing_instrument", func(i *okx.Instrument, q *okx.Ticker) { i.InstID = "ETH-USDT" }},
		{"inactive_instrument", func(i *okx.Instrument, q *okx.Ticker) { i.State = "suspend" }},
		{"invalid_instrument", func(i *okx.Instrument, q *okx.Ticker) { i.QuoteCcy = "USDC" }},
		{"invalid_instrument", func(i *okx.Instrument, q *okx.Ticker) { i.InstType = okx.InstSwap }},
		{"invalid_rules", func(i *okx.Instrument, q *okx.Ticker) { i.MinSz = "" }},
		{"invalid_rules", func(i *okx.Instrument, q *okx.Ticker) { i.TickSz = "0" }},
		{"invalid_rules", func(i *okx.Instrument, q *okx.Ticker) { i.LotSz = "-1" }},
		{"missing_ticker", func(i *okx.Instrument, q *okx.Ticker) { q.InstID = "ETH-USDT" }},
		{"invalid_ticker", func(i *okx.Instrument, q *okx.Ticker) { q.InstType = okx.InstSwap }},
		{"invalid_timestamp", func(i *okx.Instrument, q *okx.Ticker) { q.Ts = "nan" }},
		{"invalid_timestamp", func(i *okx.Instrument, q *okx.Ticker) { q.Ts = "9223372036854775807" }},
		{"stale_ticker", func(i *okx.Instrument, q *okx.Ticker) { q.Ts = ms(testNow.Add(-15001 * time.Millisecond)) }},
		{"future_ticker", func(i *okx.Instrument, q *okx.Ticker) { q.Ts = ms(testNow.Add(2001 * time.Millisecond)) }},
		{"invalid_volume", func(i *okx.Instrument, q *okx.Ticker) { q.VolCcy24h = "-1" }},
		{"invalid_book", func(i *okx.Instrument, q *okx.Ticker) { q.AskSz = "" }},
		{"invalid_book", func(i *okx.Instrument, q *okx.Ticker) { q.BidSz = "0" }},
		{"invalid_book", func(i *okx.Instrument, q *okx.Ticker) { q.BidPx = "1/2" }},
		{"crossed_book", func(i *okx.Instrument, q *okx.Ticker) { q.BidPx = q.AskPx }},
		{"crossed_book", func(i *okx.Instrument, q *okx.Ticker) { q.BidPx = "10002" }},
		{"", func(i *okx.Instrument, q *okx.Ticker) { q.Ts = ms(testNow.Add(-15 * time.Second)) }},
		{"", func(i *okx.Instrument, q *okx.Ticker) { q.Ts = ms(testNow.Add(2 * time.Second)) }},
	} {
		i, q := inst(okx.InstSpot, "BTC-USDT"), boundaryTicker()
		tc.mutate(&i, &q)
		ex := newFake()
		ex.instruments[okx.InstSpot] = []okx.Instrument{i}
		ex.tickers[okx.InstSpot] = []okx.Ticker{q}
		s := service{ex: ex, opts: Options{Now: func() time.Time { return testNow }}}
		_, scan, err := s.scanSpotLiquidity(t.Context(), nil, LiquidityInput{Pairs: []string{"BTC-USDT"}})
		if err != nil || len(scan.Results) != 1 {
			t.Fatalf("%s: %+v %v", tc.reason, scan, err)
		}
		row := scan.Results[0]
		if tc.reason == "" {
			if scan.Passed != 1 {
				t.Errorf("inclusive age boundary: %+v", row)
			}
		} else if scan.Evaluated != 0 || scan.Passed != 0 || row.Status != "unavailable" || !slices.Equal(row.Reasons, []string{tc.reason}) {
			t.Errorf("want %s: %+v", tc.reason, scan)
		}
	}
}

func TestScanSpotLiquidityMixedData(t *testing.T) {
	ex := newFake()
	btc := boundaryTicker()
	eth, sol := btc, btc
	eth.InstID, sol.InstID = "ETH-USDT", "SOL-USDT"
	ex.tickers[okx.InstSpot] = []okx.Ticker{btc, eth, sol, eth}
	for _, id := range []string{"ETH-USDT", "SOL-USDT", "SOL-USDT"} {
		ex.instruments[okx.InstSpot] = append(ex.instruments[okx.InstSpot], inst(okx.InstSpot, id))
	}
	cs := connect(t, ex, Options{})
	scan, errText := call[LiquidityScan](t, cs, "scan_spot_liquidity", map[string]any{"pairs": []string{"BTC-USDT", "ETH-USDT", "SOL-USDT", "XRP-USDT"}})
	if errText != "" || scan.Passed != 1 || scan.Evaluated != 1 || len(scan.Results) != 4 || scan.Results[0].Status != "passed" {
		t.Fatalf("mixed scan: %+v %s", scan, errText)
	}
	for i, reason := range []string{"duplicate_data", "duplicate_data", "missing_instrument"} {
		row := scan.Results[i+1]
		if row.Status != "unavailable" || !slices.Equal(row.Reasons, []string{reason}) {
			t.Errorf("unexpected row %+v", row)
		}
	}
}

func TestScanSpotLiquidityInvalidInputNoRequests(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{})
	for _, pairs := range [][]string{{}, {"BTC-USDT-SWAP"}, {"ETH-BTC"}, {"USDT-USDT"}, {"BTC-USDT", " btc-usdt "}, make([]string, 101)} {
		if _, errText := call[LiquidityScan](t, cs, "scan_spot_liquidity", map[string]any{"pairs": pairs}); errText == "" {
			t.Errorf("accepted pairs %v", pairs)
		}
	}
	for name, value := range map[string]string{"size_usdt": "0", "min_volume_24h_usdt": "-1", "max_spread_bps": "1e9"} {
		if _, errText := call[LiquidityScan](t, cs, "scan_spot_liquidity", map[string]any{"pairs": []string{"BTC-USDT"}, name: value}); errText == "" {
			t.Errorf("accepted %s=%s", name, value)
		}
	}
	if len(ex.calls) != 0 || ex.writes() != 0 {
		t.Fatalf("invalid scan reached exchange: %v", ex.calls)
	}
}

type failedSpotTickers struct{ *fakeExchange }

func (f failedSpotTickers) Tickers(context.Context, string) ([]okx.Ticker, error) {
	return nil, errors.New("feed unavailable")
}

func TestScanSpotLiquidityPublicError(t *testing.T) {
	cs := connect(t, failedSpotTickers{newFake()}, Options{})
	if _, errText := call[LiquidityScan](t, cs, "scan_spot_liquidity", map[string]any{"pairs": []string{"BTC-USDT"}}); !strings.Contains(errText, "feed unavailable") {
		t.Fatalf("missing feed error: %s", errText)
	}
}
