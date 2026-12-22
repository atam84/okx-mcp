package main

import (
	"context"
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"

	"okx-mcp/internal/ladder"
	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/okx"
)

// swingMarket answers hourly candles swinging 6% around 100.
type swingMarket struct{ candleMarket }

func (s *swingMarket) HistoryCandles(_ context.Context, _, _ string, after int64, limit int) ([]okx.Candle, error) {
	s.calls++
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }
	var out []okx.Candle
	for ms := after - 3600000; len(out) < limit; ms -= 3600000 {
		i := float64(ms / 3600000)
		o, c := 100*(1+0.06*math.Sin(i/12)), 100*(1+0.06*math.Sin((i+1)/12))
		out = append(out, okx.Candle{OpenMS: ms, Open: f(o), High: f(math.Max(o, c)), Low: f(math.Min(o, c)), Close: f(c), Volume: "1", QuoteVolume: "100", Confirmed: true})
	}
	return out, nil
}

func TestBacktestLadderCommand(t *testing.T) {
	isolateStore(t)
	market := &swingMarket{}
	old := marketClient
	marketClient = func(bool) (marketdata.Exchange, error) { return market, nil }
	t.Cleanup(func() { marketClient = old })

	code, out := cliOutput(t, "backtest", "ladder", "-instrument", "OP-USDT", "-timeframe", "1h", "-days", "30", "-steps", "2,3")
	if code != 0 || !strings.Contains(out, "OP-USDT 1h") || !strings.Contains(out, "720 candles, 0 missing, 720 fetched") ||
		!strings.Contains(out, "Holding the coin:") || !strings.Contains(out, "core 50%, 4 tiers, start coins, buy-back all, rally stop none, fees 8/10 bps") {
		t.Fatal(code, out)
	}
	calls := market.calls
	code, out = cliOutput(t, "backtest", "ladder", "-instrument", "OP-USDT", "-timeframe", "1h", "-days", "30", "-offline", "-json",
		"-start-from", "mixed", "-coin-pct", "25", "-buyback", "same_quantity", "-stop-pct", "5")
	var r ladder.Report
	if code != 0 || json.Unmarshal([]byte(out), &r) != nil || len(r.Runs) != 3 || r.Config.CoinPct != 25 || r.Config.StopPct != 5 || market.calls != calls {
		t.Fatal(code, out, market.calls)
	}
	for _, bad := range [][]string{
		{},
		{"-instrument", "OP-USDT", "-steps", "two"},
		{"-instrument", "OP-USDT", "-as-of", "today"},
		{"-instrument", "OP-USDT", "-start-from", "btc"},
		{"-instrument", "ADA-USDT", "-offline"},
	} {
		if code, out := cliOutput(t, append([]string{"backtest", "ladder"}, bad...)...); code == 0 {
			t.Errorf("%v accepted: %s", bad, out)
		}
	}
	if code, out := cliOutput(t, "help", "backtest", "ladder"); code != 0 || !strings.Contains(out, "strategy T") || !strings.Contains(out, "-stop-pct") {
		t.Fatal(code, out)
	}
}
