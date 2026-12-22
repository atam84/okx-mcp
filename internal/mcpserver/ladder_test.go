package mcpserver

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"testing"

	"okx-mcp/internal/ladder"
	"okx-mcp/internal/okx"
)

// swingCandles answers HistoryCandles with a price swinging 6% around 100.
func swingCandles(ex *fakeExchange) {
	ex.candles = func(id, frame string, after int64, limit int) ([]okx.Candle, error) {
		step := candleSteps[strings.ToLower(frame)].Milliseconds()
		if id != "OP-USDT" || step == 0 {
			return nil, errors.New("unexpected query")
		}
		var out []okx.Candle
		for k := 1; k <= limit; k++ {
			at := after - int64(k)*step
			i := float64(at / step)
			o, c := 100*(1+0.06*math.Sin(i/12)), 100*(1+0.06*math.Sin((i+1)/12))
			f := func(v float64) string { return strconv.FormatFloat(v, 'f', 6, 64) }
			out = append(out, okx.Candle{OpenMS: at, Open: f(o), High: f(math.Max(o, c) * 1.001), Low: f(math.Min(o, c) * 0.999), Close: f(c),
				Volume: "1", QuoteVolume: "100", Confirmed: true})
		}
		return out, nil
	}
}

func TestBacktestLadder(t *testing.T) {
	isolateData(t)
	ex := newFake()
	swingCandles(ex)
	cs := connect(t, ex, Options{CredentialsErr: errors.New("no credentials")})

	args := map[string]any{"instrument": "op-usdt", "timeframe": "1h", "days": 30}
	r, msg := call[ladder.Report](t, cs, "backtest_ladder", args)
	if msg != "" || r.Instrument != "OP-USDT" || r.Candles != 720 || r.Missing != 0 || r.Fetched != 720 || len(r.Runs) != 3 {
		t.Fatalf("%+v %s", r, msg)
	}
	if c := r.Config; c.CorePct != 50 || c.Tiers != 4 || c.StartFrom != "coins" || c.Buyback != "all" || c.MakerBps != 8 || c.TakerBps != 10 || c.CapitalUSDT != 100 {
		t.Fatalf("defaults %+v", c)
	}
	for i, run := range r.Runs {
		if run.StepPct != ladder.DefaultSteps[i] || run.Full.RoundTrips == 0 || run.FirstHalf.Days+run.SecondHalf.Days != run.Full.Days ||
			run.Full.VsHoldUSDT != run.Full.ResultUSDT-run.Full.HoldResultUSDT {
			t.Fatalf("run %+v", run)
		}
	}
	if ex.writes() != 0 || ex.calls["HistoryCandles 1H"] != 3 {
		t.Fatalf("calls %v", ex.calls)
	}

	// The stored history answers offline with no request; explicit zeros stay zeros.
	args = map[string]any{"instrument": "OP-USDT", "timeframe": "1h", "days": 30, "offline": true, "steps_pct": []float64{2, 2},
		"core_pct": 0, "maker_bps": 0, "taker_bps": 0, "start_from": "usdt", "buyback": "same_quantity"}
	r, msg = call[ladder.Report](t, cs, "backtest_ladder", args)
	if msg != "" || len(r.Runs) != 1 || r.Config.CorePct != 0 || r.Config.MakerBps != 0 || r.Runs[0].Full.FeesUSDT != 0 || ex.calls["HistoryCandles 1H"] != 3 {
		t.Fatalf("offline %+v %s %v", r, msg, ex.calls)
	}

	// One call fetches at most ladderPages pages; the rest stays missing.
	r, msg = call[ladder.Report](t, cs, "backtest_ladder", map[string]any{"instrument": "OP-USDT", "days": 63})
	if msg != "" || ex.calls["HistoryCandles 5m"] != ladderPages || r.Fetched != 300*ladderPages || r.Missing != 63*288-300*ladderPages {
		t.Fatalf("bounded fetch %+v %s %v", r, msg, ex.calls)
	}

	for _, bad := range []map[string]any{
		{"instrument": "OP-USDT", "timeframe": "4h"},
		{"instrument": "OP-USDC"},
		{"instrument": "OP-USDT", "days": 400},
		{"instrument": "OP-USDT", "steps_pct": []float64{1, 2, 3, 4, 5, 6, 7}},
		{"instrument": "OP-USDT", "steps_pct": []float64{0}},
		{"instrument": "OP-USDT", "core_pct": 99},
		{"instrument": "OP-USDT", "as_of": "yesterday"},
		{"instrument": "OP-USDT", "as_of": "2027-01-01T00:00:00Z"},
		{"instrument": "ADA-USDT", "offline": true},
	} {
		if _, msg := call[ladder.Report](t, cs, "backtest_ladder", bad); msg == "" {
			t.Errorf("accepted %v", bad)
		}
	}
}
