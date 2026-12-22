package indicators

import (
	"math"
	"slices"
	"testing"
)

// lcg is a reproducible price walk, shared with the reference below.
func lcg(n int) []Bar {
	x, c := int64(7), int64(1000)
	out := make([]Bar, n)
	for i := range out {
		x = (x*1103515245 + 12345) % (1 << 31)
		c = max(200, c+(x>>16)%41-20)
		out[i] = Bar{OpenMS: int64(i) * 3600000, High: float64(c+(x>>8)%13) / 10, Low: float64(c-(x>>12)%11) / 10, Close: float64(c) / 10, VolumeUSDT: float64(50 + (x>>10)%200)}
	}
	return out
}

func list(v Values) []float64 {
	return []float64{v.RSI14, *v.ATR14, v.EMA20, v.EMA50, v.SMA20, v.SMA50, *v.SMA200, v.MACD, v.MACDSignal, v.MACDHistogram, v.BollingerUpper, v.BollingerLower, *v.VolumeRatio20}
}

// The expected values come from a separate Python program that applies the
// textbook definitions with exact fractions.
func TestAtMatchesReference(t *testing.T) {
	want := []float64{50.01023205948443, 1.7052063262286747, 113.00353777879398, 112.52782728517676, 112.265, 113.438, 107.9365, 0.4175766077563512, 0.12173377133180306, 0.2958428364245481, 115.71421730251951, 108.81578269748049, 1.8522684664416948}
	v, ok := At(lcg(Window))
	if !ok {
		t.Fatal("no values")
	}
	for i, got := range list(v) {
		if math.Abs(got-want[i]) > 1e-9*math.Max(1, math.Abs(want[i])) {
			t.Errorf("value %d: %v, want %v", i, got, want[i])
		}
	}
	if _, ok := At(lcg(Min - 1)); ok {
		t.Error("too few candles accepted")
	}
	if v, ok := At(lcg(Min)); !ok || v.SMA200 != nil {
		t.Error("50 candles give no SMA 200")
	}
}

func TestProvisional(t *testing.T) {
	bars := lcg(Window + 5)
	closed, last := bars[:len(bars)-1], bars[len(bars)-1]
	v, ok := Provisional(closed, last.Close)
	done, _ := At(bars[5:])
	if !ok || v.ATR14 != nil || v.VolumeRatio20 != nil || v.RSI14 != done.RSI14 || v.MACD != done.MACD || *v.SMA200 != *done.SMA200 {
		t.Fatalf("%+v %+v", v, done)
	}
	if _, ok := Provisional(closed, 0); ok {
		t.Error("no price accepted")
	}
}

func TestSignals(t *testing.T) {
	long := 10.0
	p := func(at int64, closeAt, hist, fast, rsi float64) Point {
		return Point{OpenMS: at, Close: closeAt, Values: Values{MACDHistogram: hist, EMA20: fast, EMA50: 5, SMA200: &long, RSI14: rsi, BollingerUpper: 12, BollingerLower: 8}}
	}
	got := Signals([]Point{p(0, 9, -1, 4, 50), p(1, 13, 1, 6, 71), p(2, 7, -1, 4, 29), p(4, 13, 1, 6, 71)}, 1)
	var kinds []string
	for _, s := range got {
		kinds = append(kinds, s.Kind)
	}
	want := []string{"macd_cross_up", "ema_20_50_cross_up", "close_above_sma_200", "rsi_above_70", "close_above_bollinger",
		"macd_cross_down", "ema_20_50_cross_down", "close_below_sma_200", "rsi_below_30", "close_below_bollinger"}
	if !slices.Equal(kinds, want) || got[9].OpenMS != 2 {
		t.Fatalf("%v", got)
	}
}

func TestText(t *testing.T) {
	for v, want := range map[float64]string{0.1 + 0.2: "0.3", 0.000001234: "0.000001234", 90123.45: "90123.45", -7: "-7"} {
		if got := Text(v); got != want {
			t.Errorf("%v: %s", v, got)
		}
	}
}
