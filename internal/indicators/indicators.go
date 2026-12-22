// Package indicators is the one place where okx-mcp computes technical
// indicators: the MCP tools, the data store, the daemon and the watch all
// call it. It only does arithmetic on candles already read.
package indicators

import (
	"math"
	"strconv"

	"github.com/atam84/okx-mcp/sdk/go"
)

const (
	// Window is the number of consecutive closed candles behind a stored
	// value, the candle included. A fixed window makes a value depend on
	// those candles alone, never on how far the history went back, so it
	// can be recomputed identically at any time.
	Window = 250
	// Min is the fewest candles At accepts.
	Min = 50
	// Version names the formulas and the window. Raise it when a change
	// alters a value: stored values of another version are recomputed.
	Version = 1
)

// Frames are the timeframes whose indicators are stored.
var Frames = []string{"5m", "1h", "4h", "1d", "1d_okx"}

// Bar is one candle; VolumeUSDT is its quote volume.
type Bar struct {
	OpenMS                       int64
	High, Low, Close, VolumeUSDT float64
}

// Values are the indicators of one candle.
type Values = plugin.Indicators

// wilder averages gains and losses, or true ranges, as Wilder does: the
// mean of the first n values, then (mean*(n-1)+x)/n.
type wilder struct {
	n, seen int
	mean    float64
}

func (w *wilder) add(x float64) {
	if w.seen++; w.seen < w.n {
		w.mean += x
	} else if w.seen == w.n {
		w.mean = (w.mean + x) / float64(w.n)
	} else {
		w.mean = (w.mean*float64(w.n-1) + x) / float64(w.n)
	}
}

// RSI is Wilder's RSI over the closes, or false without n+1 of them. It is
// 50 when the price never moved.
func RSI(closes []float64, n int) (float64, bool) {
	if n < 1 || len(closes) <= n {
		return 0, false
	}
	up, down := wilder{n: n}, wilder{n: n}
	for i := 1; i < len(closes); i++ {
		d := closes[i] - closes[i-1]
		up.add(max(d, 0))
		down.add(max(-d, 0))
	}
	if down.mean == 0 {
		if up.mean == 0 {
			return 50, true
		}
		return 100, true
	}
	return 100 - 100/(1+up.mean/down.mean), true
}

// emas is the exponential average seeded with the mean of the first n
// values; its first element belongs to values[n-1].
func emas(values []float64, n int) []float64 {
	v := mean(values[:n])
	out := append(make([]float64, 0, len(values)-n+1), v)
	for _, x := range values[n:] {
		v += (x - v) * 2 / float64(n+1)
		out = append(out, v)
	}
	return out
}

func mean(values []float64) float64 {
	var sum float64
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}

func last(values []float64) float64 { return values[len(values)-1] }

func closesOnly(closes []float64) Values {
	var v Values
	v.RSI14, _ = RSI(closes, 14)
	v.EMA20, v.EMA50 = last(emas(closes, 20)), last(emas(closes, 50))
	n := len(closes)
	v.SMA20, v.SMA50 = mean(closes[n-20:]), mean(closes[n-50:])
	if n >= 200 {
		x := mean(closes[n-200:])
		v.SMA200 = &x
	}
	fast, line := emas(closes, 12), emas(closes, 26)
	for i := range line {
		line[i] = fast[i+14] - line[i]
	}
	v.MACD, v.MACDSignal = last(line), last(emas(line, 9))
	v.MACDHistogram = v.MACD - v.MACDSignal
	var square float64
	for _, x := range closes[n-20:] {
		square += (x - v.SMA20) * (x - v.SMA20)
	}
	width := 2 * math.Sqrt(square/20)
	v.BollingerUpper, v.BollingerLower = v.SMA20+width, v.SMA20-width
	return v
}

// At returns the indicators of the last of consecutive closed candles,
// oldest first, or false with fewer than Min. Stored values use exactly
// Window candles.
func At(bars []Bar) (Values, bool) {
	if len(bars) < Min {
		return Values{}, false
	}
	closes := make([]float64, len(bars))
	atr := wilder{n: 14}
	for i, b := range bars {
		closes[i] = b.Close
		if i > 0 {
			prev := closes[i-1]
			atr.add(max(b.High, prev) - min(b.Low, prev))
		}
	}
	v := closesOnly(closes)
	v.ATR14 = &atr.mean
	n := len(bars)
	var volume float64
	for _, b := range bars[n-21 : n-1] {
		volume += b.VolumeUSDT
	}
	if volume > 0 {
		x := bars[n-1].VolumeUSDT / (volume / 20)
		v.VolumeRatio20 = &x
	}
	return v, true
}

// Provisional returns the indicators as if the candle in progress closed at
// price: bars are the closed candles before it. The range and the volume of
// an unfinished candle say little, so ATR14 and VolumeRatio20 stay absent.
func Provisional(bars []Bar, price float64) (Values, bool) {
	if len(bars) < Min || !(price > 0) {
		return Values{}, false
	}
	closes := make([]float64, 0, Window)
	for _, b := range bars[max(0, len(bars)-Window+1):] {
		closes = append(closes, b.Close)
	}
	return closesOnly(append(closes, price)), true
}

// Text writes v as a plain decimal of 12 significant digits, beyond which a
// value only shows rounding noise.
func Text(v float64) string { return strconv.FormatFloat(Round(v), 'f', -1, 64) }

// Round keeps 12 significant digits.
func Round(v float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'g', 12, 64), 64)
	return r
}

// Rounded is v with every value rounded, for display.
func Rounded(v Values) Values {
	for _, p := range []*float64{&v.RSI14, &v.EMA20, &v.EMA50, &v.SMA20, &v.SMA50, &v.MACD, &v.MACDSignal, &v.MACDHistogram, &v.BollingerUpper, &v.BollingerLower} {
		*p = Round(*p)
	}
	for _, p := range []**float64{&v.ATR14, &v.SMA200, &v.VolumeRatio20} {
		if *p != nil {
			x := Round(**p)
			*p = &x
		}
	}
	return v
}

// Point is a candle with its indicators.
type Point struct {
	OpenMS int64
	Close  float64
	Values
}

// Signal is a change between two consecutive candles.
type Signal struct {
	OpenMS int64
	Kind   string
}

// Signals lists the crossings of a series, oldest first: MACD and its
// signal line, EMA20 and EMA50, the close and SMA200, RSI entering 30 or 70,
// and closes leaving the Bollinger bands. Points that do not follow each
// other by step are not compared.
func Signals(points []Point, step int64) []Signal {
	out := []Signal{}
	for i := 1; i < len(points); i++ {
		a, b := points[i-1], points[i]
		if b.OpenMS-a.OpenMS != step {
			continue
		}
		add := func(kind string) { out = append(out, Signal{b.OpenMS, kind}) }
		cross := func(before, after float64, up, down string) {
			if before <= 0 && after > 0 {
				add(up)
			} else if before >= 0 && after < 0 {
				add(down)
			}
		}
		cross(a.MACDHistogram, b.MACDHistogram, "macd_cross_up", "macd_cross_down")
		cross(a.EMA20-a.EMA50, b.EMA20-b.EMA50, "ema_20_50_cross_up", "ema_20_50_cross_down")
		if a.SMA200 != nil && b.SMA200 != nil {
			cross(a.Close-*a.SMA200, b.Close-*b.SMA200, "close_above_sma_200", "close_below_sma_200")
		}
		if a.RSI14 >= 30 && b.RSI14 < 30 {
			add("rsi_below_30")
		}
		if a.RSI14 <= 70 && b.RSI14 > 70 {
			add("rsi_above_70")
		}
		if a.Close <= a.BollingerUpper && b.Close > b.BollingerUpper {
			add("close_above_bollinger")
		}
		if a.Close >= a.BollingerLower && b.Close < b.BollingerLower {
			add("close_below_bollinger")
		}
	}
	return out
}
