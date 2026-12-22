package mcpserver

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/indicatorhistory"
	"okx-mcp/internal/indicators"
	"okx-mcp/internal/okx"
)

func TestSpotIndicatorsSeries(t *testing.T) {
	for _, tc := range []struct {
		step                          int
		rsi, ema20, ema50, macd, mean string
	}{
		{1, "100", "139.5", "124.5", "7", "139.5"},
		{-1, "0", "60.5", "75.5", "-7", "60.5"},
		{0, "50", "100", "100", "0", "100"},
	} {
		bars := make([]ClosedCandle, 50)
		for i := range bars {
			price := 100 + i*tc.step
			bars[i] = ClosedCandle{High: strconv.Itoa(price + 1), Low: strconv.Itoa(price - 1), Close: strconv.Itoa(price)}
		}
		r, err := spotIndicators(bars)
		if err != nil {
			t.Fatal(err)
		}
		if r.RSI != tc.rsi || r.ATR != "2" || r.EMA20 != tc.ema20 || r.EMA50 != tc.ema50 || r.MACD != tc.macd || r.Signal != r.MACD || r.Histogram != "0" || r.Middle != tc.mean {
			t.Fatal(r)
		}
		if tc.step == 0 && (r.Lower != "100" || r.Upper != "100") {
			t.Fatal(r)
		}
		if tc.step == 1 && (!strings.HasPrefix(r.Upper, "151.03256259") || !strings.HasPrefix(r.Lower, "127.96743740")) {
			t.Fatal(r)
		}
	}
}

func flatHistory(id, frame string, after int64, limit int) ([]okx.Candle, error) {
	step := candleSteps[strings.ToLower(frame)].Milliseconds()
	bars := make([]okx.Candle, limit)
	for i := range bars {
		bars[i] = candleAt(after - int64(i+1)*step)
	}
	return bars, nil
}

func TestSpotIndicatorsMCP(t *testing.T) {
	isolateData(t)
	ex := newFake()
	ex.candles = flatHistory
	cs := connect(t, ex, Options{CredentialsErr: okx.ErrNoCredentials})
	for _, args := range []map[string]any{
		{"instrument": "BTC-USDT", "limit": 49}, {"instrument": "BTC-USDT", "timeframe": "1w"},
		{"instrument": "BTC-USDT", "as_of": testNow.Add(time.Minute).Format(time.RFC3339)}, {"instrument": "BTC-USDT-SWAP"},
	} {
		if _, msg := call[SpotIndicators](t, cs, "get_spot_indicators", args); msg == "" || len(ex.calls) > 0 {
			t.Fatal(msg, ex.calls)
		}
	}
	args := map[string]any{"instrument": "BTC-USDT", "offline": true}
	if _, msg := call[SpotIndicators](t, cs, "get_spot_indicators", args); !strings.Contains(msg, "missing") || len(ex.calls) > 0 {
		t.Fatal(msg)
	}
	args["offline"] = false
	got, msg := call[SpotIndicators](t, cs, "get_spot_indicators", args)
	if msg != "" || got.RSI != "50" || got.ATR != "2" || got.Window.Count != 250 || !got.Window.End.Equal(testNow) || got.Window.Timeframe != "5m" {
		t.Fatal(got, msg)
	}
	args["offline"] = true
	cached, msg := call[SpotIndicators](t, cs, "get_spot_indicators", args)
	if msg != "" || !reflect.DeepEqual(got, cached) || len(ex.calls) != 1 || ex.callCount("HistoryCandles 5m") != 1 {
		t.Fatal(cached, msg, ex.calls)
	}
}

func TestIndicatorHistory(t *testing.T) {
	isolateData(t)
	ex := newFake()
	swingCandles(ex)
	ex.tickers[okx.InstSpot] = append(ex.tickers[okx.InstSpot], okx.Ticker{InstID: "OP-USDT", Last: "101"})
	cs := connect(t, ex, Options{CredentialsErr: okx.ErrNoCredentials})
	r, msg := call[indicatorhistory.Report](t, cs, "get_indicator_history", map[string]any{"instrument": "op-usdt", "limit": 200, "current": true})
	if msg != "" || r.Timeframe != "1h" || len(r.Rows) != 200 || r.Missing != 0 || r.Current == nil || r.Current.Price != 101 || r.Current.ATR14 != nil || r.Rows[199].ATR14 == nil || len(r.Signals) == 0 {
		t.Fatalf("%+v %s", r, msg)
	}
	// The last row and get_spot_indicators agree.
	one, msg := call[SpotIndicators](t, cs, "get_spot_indicators", map[string]any{"instrument": "OP-USDT", "timeframe": "1h", "offline": true})
	last := r.Rows[199]
	if msg != "" || one.RSI != indicators.Text(last.RSI14) || one.MACD != indicators.Text(last.MACD) || one.SMA200 != indicators.Text(*last.SMA200) || one.Volume != indicators.Text(*last.VolumeRatio20) {
		t.Fatalf("%+v %+v %s", one, last, msg)
	}
	// The same rows offline, without a request.
	calls := ex.calls["HistoryCandles 1H"]
	again, msg := call[indicatorhistory.Report](t, cs, "get_indicator_history", map[string]any{"instrument": "OP-USDT", "limit": 200, "offline": true})
	if msg != "" || !reflect.DeepEqual(again.Rows, r.Rows) || !reflect.DeepEqual(again.Signals, r.Signals) || ex.calls["HistoryCandles 1H"] != calls {
		t.Fatal(msg, ex.calls)
	}
	if short, msg := call[indicatorhistory.Report](t, cs, "get_indicator_history", map[string]any{"instrument": "OP-USDT", "limit": 500, "offline": true}); msg != "" || short.Missing != 299 {
		t.Fatal(short.Missing, msg)
	}
	for _, bad := range []map[string]any{{"instrument": "OP-USDT", "limit": 501}, {"instrument": "OP-USDT", "timeframe": "1m"}, {"instrument": "OP-USDC"},
		{"instrument": "OP-USDT", "as_of": "today"}, {"instrument": "OP-USDT", "as_of": "2030-01-01T00:00:00Z"}, {"instrument": "OP-USDT", "current": true, "offline": true}} {
		if _, msg := call[indicatorhistory.Report](t, cs, "get_indicator_history", bad); msg == "" {
			t.Errorf("accepted %v", bad)
		}
	}
}
