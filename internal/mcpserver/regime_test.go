package mcpserver

import (
	"errors"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

const regimeTool = "analyze_spot_regime"

// A linear path ends at 200 at noon. For a slope of +1 the hourly
// EMA20, EMA50 and the three-hour change are exactly 190.5, 175.5 and 3.
func regimeFeed(pairSlope, btcSlope int, edit func(string, string, int, *okx.Candle)) *fakeExchange {
	ex := newFake()
	ex.candles = func(id, frame string, after int64, limit int) ([]okx.Candle, error) {
		step := candleSteps[strings.ToLower(frame)].Milliseconds()
		slope := pairSlope
		if id == btcPair {
			slope = btcSlope
		}
		rows := []okx.Candle{}
		for i := -1; i < limit; i++ {
			// Include a future, confirmed row even on historical requests.
			closeMS := after - int64(i)*step
			offset := int((closeMS - testNow.UnixMilli()) / step)
			price := strconv.Itoa(200 + slope*offset)
			c := okx.Candle{OpenMS: closeMS - step, Open: price, Low: price, High: price, Close: price, Volume: "1", QuoteVolume: price, Confirmed: true}
			if edit != nil {
				edit(id, frame, offset, &c)
			}
			rows = append(rows, c)
		}
		return rows, nil
	}
	return ex
}

func TestRegimeHourlyBoundaryAndOffline(t *testing.T) {
	for _, trading := range []bool{false, true} {
		t.Setenv("OKX_CANDLES_DIR", t.TempDir())
		ex := regimeFeed(1, 1, nil)
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: errors.New("no credentials")})
		args := map[string]any{"instrument": " eth-usdt ", "as_of": "2026-10-31T13:00:00+01:00", "spread_bps": "2", "latency_ms": 50, "max_latency_ms": 50}
		r, msg := call[regimeResult](t, cs, regimeTool, args)
		if msg != "" || r.Regime != "uptrend" || r.Abstain || len(r.Reasons) != 0 || len(r.Markets) != 2 || !r.AsOf.Equal(testNow) {
			t.Fatalf("%+v %s", r, msg)
		}
		for i, m := range r.Markets {
			if len(m.Checks) != 2 || m.Instrument != []string{"ETH-USDT", btcPair}[i] || m.Regime != "uptrend" {
				t.Fatalf("market %+v", m)
			}
			prev, now := m.Checks[0], m.Checks[1]
			if !prev.CloseTime.Equal(testNow.Add(-5*time.Minute)) || !prev.HourlyCloseTime.Equal(testNow.Add(-time.Hour)) ||
				prev.EMA20 != "189.5" || prev.EMA50 != "174.5" || prev.Change != "3" || prev.VWAP != "193.5" ||
				!now.CloseTime.Equal(testNow) || !now.HourlyCloseTime.Equal(testNow) || now.EMA20 != "190.5" || now.EMA50 != "175.5" || now.VWAP != "194.5" || now.Change != "3" {
				t.Fatalf("lookahead or indicator error %+v", m)
			}
		}
		if len(ex.calls) != 2 || ex.callCount("HistoryCandles 1H") != 2 || ex.callCount("HistoryCandles 5m") != 2 || ex.writes() != 0 {
			t.Fatalf("unexpected calls: %v", ex.calls)
		}
		// The earlier decision reads a day file already containing noon.
		args["as_of"] = "2026-10-31T11:59:59Z"
		earlier, msg := call[regimeResult](t, cs, regimeTool, args)
		if msg != "" || earlier.Abstain || earlier.Markets[0].Checks[1] != r.Markets[0].Checks[0] {
			t.Fatalf("prior check changed: %+v %s", earlier, msg)
		}
		args["offline"] = true
		offline := newFake()
		replay, msg := call[regimeResult](t, connect(t, offline, Options{}), regimeTool, args)
		if msg != "" || len(offline.calls) > 0 || !replay.Offline || !reflect.DeepEqual(replay.Markets, earlier.Markets) {
			t.Fatalf("replay: %+v %s %v", replay, msg, offline.calls)
		}
	}
}

func TestRegimeConfirmationAndContext(t *testing.T) {
	for _, tc := range []struct {
		id           string
		pair, btc    int
		want, reason string
	}{
		{btcPair, 0, -1, "downtrend", ""},
		{"ETH-USDT", -1, -1, "downtrend", ""},
		{"ETH-USDT", 1, -1, "neutral", "btc_conflict"},
		{"ETH-USDT", 0, 1, "neutral", "ETH-USDT unconfirmed"},
		{"ETH-USDT", -1, 0, "neutral", "BTC-USDT unconfirmed"},
	} {
		t.Setenv("OKX_CANDLES_DIR", t.TempDir())
		ex := regimeFeed(tc.pair, tc.btc, nil)
		r, msg := call[regimeResult](t, connect(t, ex, Options{}), regimeTool, map[string]any{"instrument": tc.id})
		if msg != "" || r.Regime != tc.want || r.Abstain != (tc.reason != "") || tc.reason != "" && !slices.Contains(r.Reasons, tc.reason) {
			t.Errorf("%+v: %+v %s", tc, r, msg)
		}
		if tc.id == btcPair && (len(r.Markets) != 1 || ex.callCount("HistoryCandles 1H") != 1 || r.Markets[0].Checks[1].Change != "-3") {
			t.Errorf("BTC context duplicated or incorrect %+v", r)
		}
	}
}

func TestRegimeMissingDataAndShocks(t *testing.T) {
	for _, tc := range []struct {
		frame        string
		offset       int
		edit         func(*okx.Candle)
		want, reason string
	}{
		{"1H", -70, func(c *okx.Candle) { c.Confirmed = false }, "neutral", "missing_1h"},
		{"5m", -12, func(c *okx.Candle) { c.Confirmed = false }, "neutral", "missing_5m"},
		{"5m", 0, func(c *okx.Candle) { c.Volume = "0" }, "neutral", "invalid_volume"},
		{"5m", -1, func(c *okx.Candle) {
			c.Close = "190"
			c.Low = "190"
			c.QuoteVolume = "190"
			c.High = "190"
			c.Open = "190"
		}, "neutral", "unconfirmed"},
		{"5m", 0, func(c *okx.Candle) { c.High = "204.00000001" }, "shock", "range_exceeded"},
		{"5m", -1, func(c *okx.Candle) { c.High = "205" }, "neutral", "previous_shock"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			t.Setenv("OKX_CANDLES_DIR", t.TempDir())
			ex := regimeFeed(1, 1, func(id, frame string, offset int, c *okx.Candle) {
				if id == btcPair && frame == tc.frame && offset == tc.offset {
					tc.edit(c)
				}
			})
			r, msg := call[regimeResult](t, connect(t, ex, Options{}), regimeTool, map[string]any{"instrument": "ETH-USDT"})
			if msg != "" || r.Regime != tc.want || !r.Abstain || !slices.Contains(r.Reasons, btcPair+" "+tc.reason) {
				t.Errorf("%+v %s", r, msg)
			}
		})
	}
}

func TestRegimeWeightedVWAPAndRangeBoundary(t *testing.T) {
	t.Setenv("OKX_CANDLES_DIR", t.TempDir())
	ex := regimeFeed(1, 1, func(id, frame string, offset int, c *okx.Candle) {
		if frame == "5m" && offset == 0 {
			c.Volume = "11"
			c.QuoteVolume = "2200"
			c.High = "204"
		}
	})
	cs := connect(t, ex, Options{})
	args := map[string]any{"instrument": btcPair}
	r, msg := call[regimeResult](t, cs, regimeTool, args)
	if msg != "" || r.Abstain || r.Markets[0].Checks[1].VWAP != "197" || r.Markets[0].RangeBps != "200" {
		t.Fatalf("%+v %s", r, msg)
	}
	args["max_range_bps"] = "199.99"
	args["offline"] = true
	r, msg = call[regimeResult](t, cs, regimeTool, args)
	if msg != "" || !r.Abstain || r.Regime != "shock" {
		t.Fatalf("%+v %s", r, msg)
	}
}

func TestRegimeExternalShocksAndValidation(t *testing.T) {
	t.Setenv("OKX_CANDLES_DIR", t.TempDir())
	ex := newFake()
	cs := connect(t, ex, Options{})
	args := map[string]any{"instrument": btcPair, "incident": true, "spread_bps": "2.01", "latency_ms": 101, "max_latency_ms": 100}
	r, msg := call[regimeResult](t, cs, regimeTool, args)
	if msg != "" || !r.Abstain || r.Regime != "shock" || !slices.Equal(r.Reasons, []string{"incident", "spread_exceeded", "latency_exceeded"}) || len(r.Markets) != 0 {
		t.Fatalf("%+v %s", r, msg)
	}
	for field, value := range map[string]any{"instrument": "BTC-USDT-SWAP", "as_of": "2026-10-31T12:01:00Z", "max_range_bps": "1e3", "spread_bps": "-1", "max_spread_bps": "NaN", "latency_ms": 10, "max_latency_ms": -2} {
		args := map[string]any{"instrument": btcPair}
		args[field] = value
		if _, msg := call[regimeResult](t, cs, regimeTool, args); !strings.Contains(msg, field) {
			t.Errorf("%s=%v: %s", field, value, msg)
		}
	}
	r, msg = call[regimeResult](t, cs, regimeTool, map[string]any{"instrument": btcPair, "offline": true})
	if msg != "" || r.Regime != "neutral" || !r.Abstain || len(ex.calls) > 0 {
		t.Fatalf("empty cache %+v %s %v", r, msg, ex.calls)
	}
}

func TestRegimeEMAUsesExponentialWeights(t *testing.T) {
	// A single move on the last bar distinguishes EMA from the equally
	// weighted average, which would also pass the linear trend fixtures.
	hours := make([]ClosedCandle, regimeHours)
	for i := range hours {
		hours[i].Close = "100"
	}
	hours[len(hours)-1].Close = "121"
	if got := hourlyEMA(hours, 20).RatString(); got != "102" {
		t.Errorf("EMA20 = %s", got)
	}
	if got := hourlyEMA(hours, 50).RatString(); got != "1714/17" {
		t.Errorf("EMA50 = %s", got)
	}
}

func TestRegimeShockPrecedesGapsAndZeroVolume(t *testing.T) {
	for _, shock := range []bool{false, true} {
		t.Setenv("OKX_CANDLES_DIR", t.TempDir())
		ex := regimeFeed(1, 1, func(_, frame string, offset int, c *okx.Candle) {
			if frame != "5m" {
				return
			}
			c.Volume, c.QuoteVolume = "0", "0"
			if shock {
				if offset == -4 {
					c.Confirmed = false
				}
				if offset == 0 {
					c.High = "210"
				}
			}
		})
		r, msg := call[regimeResult](t, connect(t, ex, Options{}), regimeTool, map[string]any{"instrument": btcPair})
		if msg != "" || !r.Abstain || len(r.Markets) != 1 {
			t.Fatalf("%+v %s", r, msg)
		}
		if shock {
			if r.Regime != "shock" || ex.callCount("HistoryCandles 1H") != 0 {
				t.Fatalf("shock did not take priority: %+v %v", r, ex.calls)
			}
		} else if r.Regime != "neutral" || r.Markets[0].Reason != "invalid_volume" {
			t.Fatalf("undefined VWAP: %+v", r)
		}
	}
}
