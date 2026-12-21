package mcpserver

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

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
		r := indicators(bars)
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
	t.Setenv("OKX_CANDLES_DIR", t.TempDir())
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
	if msg != "" || got.RSI != "50" || got.ATR != "2" || got.Window.Count != 120 || !got.Window.End.Equal(testNow) || got.Window.Timeframe != "5m" {
		t.Fatal(got, msg)
	}
	args["offline"] = true
	cached, msg := call[SpotIndicators](t, cs, "get_spot_indicators", args)
	if msg != "" || !reflect.DeepEqual(got, cached) || len(ex.calls) != 1 || ex.callCount("HistoryCandles 5m") != 1 {
		t.Fatal(cached, msg, ex.calls)
	}
}
