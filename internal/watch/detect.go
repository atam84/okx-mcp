package watch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/news"
)

// Bar is one candle; VolumeQuote is in USDT.
type Bar struct {
	OpenMS      int64   `json:"ts"`
	Open        float64 `json:"o"`
	High        float64 `json:"h"`
	Low         float64 `json:"l"`
	Close       float64 `json:"c"`
	VolumeQuote float64 `json:"vq"`
}

// Snapshot is what the detectors read for one instrument. M5 and H1 hold
// the last closed candles followed by the period in progress, whose close
// is Last, as okx-trading's watch.py reads them. Daily holds closed daily
// candles by timeframe.
type Snapshot struct {
	Instrument string
	Last       float64
	M5         []Bar
	H1         []Bar
	Daily      map[string][]Bar
	// Since is the previous pass: touches and crossings look at the 5-minute
	// candles that end after it.
	Since int64
	Now   time.Time
}

// Metrics are the measures of watch.py's basic_metrics. A nil value lacks
// history.
type Metrics struct {
	Price    float64  `json:"price"`
	Chg1h    *float64 `json:"chg_1h_pct,omitempty"`
	Chg4h    *float64 `json:"chg_4h_pct,omitempty"`
	Chg24h   *float64 `json:"chg_24h_pct,omitempty"`
	RSI1h    *float64 `json:"rsi_1h,omitempty"`
	VolRatio *float64 `json:"volume_ratio,omitempty"`
}

func pct(a, b float64) float64 { return (a/b - 1) * 100 }

// tail is Python's s[-n:].
func tail(s []Bar, n int) []Bar { return s[max(0, len(s)-n):] }

// RSI is Wilder's RSI seeded with the mean of the first n changes, as
// watch.py computes it.
func RSI(closes []float64, n int) *float64 {
	if len(closes) <= n {
		return nil
	}
	d := make([]float64, len(closes)-1)
	for i := range d {
		d[i] = closes[i+1] - closes[i]
	}
	var g, l float64
	for _, x := range d[:n] {
		g += max(x, 0)
	}
	for _, x := range d[:n] {
		l += max(-x, 0)
	}
	g, l = g/float64(n), l/float64(n)
	for _, x := range d[n:] {
		g = (g*float64(n-1) + max(x, 0)) / float64(n)
		l = (l*float64(n-1) + max(-x, 0)) / float64(n)
	}
	v := 100.0
	if l != 0 {
		v = 100 - 100/(1+g/l)
	}
	return &v
}

// Measure computes the metrics of a snapshot.
func Measure(s Snapshot) Metrics {
	m := Metrics{Price: s.Last}
	val := func(v float64) *float64 { return &v }
	if n := len(s.M5); n > 12 {
		m.Chg1h = val(pct(s.Last, s.M5[n-13].Close))
	}
	if n := len(s.M5); n > 48 {
		m.Chg4h = val(pct(s.Last, s.M5[n-49].Close))
	}
	if n := len(s.H1); n > 24 {
		m.Chg24h = val(pct(s.Last, s.H1[n-25].Close))
	}
	closes := make([]float64, len(s.H1))
	for i, b := range s.H1 {
		closes[i] = b.Close
	}
	m.RSI1h = RSI(closes, 14)
	// h1[-25:-1]: the 24 closed hours before the one in progress.
	var hourly []Bar
	if n := len(s.H1); n > 1 {
		hourly = s.H1[max(0, n-25) : n-1]
	}
	var sum float64
	for _, b := range hourly {
		sum += b.VolumeQuote
	}
	if len(hourly) > 0 {
		if avg := sum / float64(len(hourly)); avg != 0 {
			var recent float64
			for _, b := range tail(s.M5, 12) {
				recent += b.VolumeQuote
			}
			m.VolRatio = val(recent / avg)
		}
	}
	return m
}

// window is the low and high of the 5-minute candles that end after since,
// or the last price.
func window(s Snapshot) (lo, hi float64) {
	lo, hi = s.Last, s.Last
	first := true
	for _, b := range s.M5 {
		if b.OpenMS+5*60*1000 <= s.Since {
			continue
		}
		if first {
			lo, hi, first = b.Low, b.High, false
			continue
		}
		lo, hi = min(lo, b.Low), max(hi, b.High)
	}
	return lo, hi
}

// Alert is one detector result before deduplication.
type Alert = datastore.WatchAlert

// Cooldowns repeat watch.py's dedupe_h.
const (
	cooldown      = 4 * time.Hour
	dayCooldown   = 36 * time.Hour
	spikeCooldown = 24 * time.Hour
	newsCooldown  = 7 * 24 * time.Hour
	newsWindow    = 24 * time.Hour
)

// riskNews are the news categories news-risk reports.
var riskNews = []string{"SECURITY", "DELISTING", "NETWORK_OUTAGE"}

// majors use the lower big-move thresholds.
var majors = map[string]bool{"BTC-USDT": true, "ETH-USDT": true}

// Input is everything one detector of one entry may read.
type Input struct {
	Entry    Entry
	Snapshot Snapshot
	Metrics  Metrics
	// Orders are the open journal orders of the entry's instruments.
	Orders []datastore.JournalOrder
	// News maps the entry's base asset to its recent articles.
	News []news.Item
	// State is the detector's stored state, empty on its first pass.
	State string
}

// Output is a detector's alerts and its new state; empty keeps none.
type Output struct {
	Alerts []Alert
	State  string
}

func num(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }

func data(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// Evaluate runs one detector.
func Evaluate(d Detector, in Input) (Output, error) {
	e, s, m := in.Entry, in.Snapshot, in.Metrics
	severity := func(fallback string) string {
		if d.Severity != "" {
			return d.Severity
		}
		return fallback
	}
	alert := func(kind, sev, key, msg string, cool time.Duration, extra any) Alert {
		return Alert{Entry: e.ID, Instrument: s.Instrument, Detector: d.String(), Kind: kind, Severity: severity(sev),
			Message: msg, Data: data(extra), Key: e.ID + ":" + key, Cooldown: cool}
	}
	var out Output
	switch d.Name {
	case "price-cross":
		lo, hi := window(s)
		dir := map[bool]string{true: "up", false: "down"}[d.Up]
		if prev, err := strconv.ParseFloat(in.State, 64); err == nil && prev > 0 {
			if d.Up && prev < d.Level && hi >= d.Level || !d.Up && prev > d.Level && lo <= d.Level {
				out.Alerts = append(out.Alerts, alert("price-cross", Action, "cross:"+num(d.Level)+":"+dir,
					fmt.Sprintf("crossed %s %s (range %s-%s), now %s", num(d.Level), dir, num(lo), num(hi), num(s.Last)), cooldown,
					map[string]any{"level": d.Level, "direction": dir, "low": lo, "high": hi, "price": s.Last}))
			}
		}
		out.State = num(s.Last)
	case "big-move":
		t1, t4 := 5.0, 8.0
		if majors[s.Instrument] {
			t1, t4 = 3, 4
		}
		if d.A > 0 {
			t1, t4 = d.A, d.B
		}
		for _, c := range []struct {
			name      string
			v         *float64
			threshold float64
		}{{"1h", m.Chg1h, t1}, {"4h", m.Chg4h, t4}} {
			if c.v == nil || math.Abs(*c.v) < c.threshold {
				continue
			}
			dir, sev := "up", Info
			if *c.v < 0 {
				dir = "down"
			}
			if *c.v < 0 || e.Held {
				sev = Action
			}
			out.Alerts = append(out.Alerts, alert("big-move", sev, "move"+c.name+":"+dir,
				fmt.Sprintf("%+.1f%% in %s, now %s", *c.v, c.name, num(s.Last)), cooldown, m))
		}
	case "rsi":
		if m.RSI1h == nil || m.Chg24h == nil {
			return out, nil
		}
		r, c24 := *m.RSI1h, *m.Chg24h
		if r <= d.A && c24 <= d.B {
			out.Alerts = append(out.Alerts, alert("oversold-dip", Action, "dip",
				fmt.Sprintf("RSI(1h) %.0f, %+.1f%% in 24h, now %s", r, c24, num(s.Last)), cooldown, m))
		}
		if r >= d.C && c24 >= d.D {
			sev := Info
			if e.Held {
				sev = Action
			}
			out.Alerts = append(out.Alerts, alert("overbought-spike", sev, "spike",
				fmt.Sprintf("RSI(1h) %.0f, %+.1f%% in 24h, now %s", r, c24, num(s.Last)), spikeCooldown, m))
		}
	case "volume-spike":
		if m.VolRatio != nil && *m.VolRatio >= d.A && m.Chg1h != nil && math.Abs(*m.Chg1h) >= d.B {
			out.Alerts = append(out.Alerts, alert("volume-spike", Info, "vol",
				fmt.Sprintf("last hour volume x%.1f the 24h average, %+.1f%% in 1h", *m.VolRatio, *m.Chg1h), cooldown, m))
		}
	case "daily-close-level":
		bars := s.Daily[d.Frame]
		if len(bars) == 0 {
			return out, fmt.Errorf("no closed %s candle", d.Frame)
		}
		last := bars[len(bars)-1]
		if d.Up && last.Close > d.Level || !d.Up && last.Close < d.Level {
			at, key := closed(last)
			dir := map[bool]string{true: "above", false: "below"}[d.Up]
			out.Alerts = append(out.Alerts, alert("daily-close-level", Action, "close:"+num(d.Level)+":"+dir+":"+d.Frame+":"+key,
				fmt.Sprintf("daily close %s at %s (%s) is %s the %s level", num(last.Close), at, d.Frame, dir, num(d.Level)), dayCooldown,
				map[string]any{"close": last.Close, "closed_at": at, "timeframe": d.Frame, "level": d.Level, "direction": dir}))
		}
	case "regime":
		bars := s.Daily[d.Frame]
		if len(bars) < d.Period {
			return out, fmt.Errorf("only %d closed %s candles for SMA%d", len(bars), d.Frame, d.Period)
		}
		var sum float64
		for _, b := range bars[len(bars)-d.Period:] {
			sum += b.Close
		}
		sma := sum / float64(d.Period)
		last := bars[len(bars)-1]
		regime := "bear"
		if last.Close >= sma {
			regime = "bull"
		}
		at, key := closed(last)
		if in.State != "" && in.State != regime {
			out.Alerts = append(out.Alerts, alert("regime-flip", Action, "regime:"+d.Frame+":"+key,
				fmt.Sprintf("daily close %s at %s (%s) vs SMA%d %s: regime is now %s (was %s)", num(last.Close), at, d.Frame, d.Period,
					strconv.FormatFloat(sma, 'f', 2, 64), strings.ToUpper(regime), in.State), dayCooldown,
				map[string]any{"close": last.Close, "sma": sma, "closed_at": at, "timeframe": d.Frame, "regime": regime, "previous": in.State}))
		}
		out.State = regime
	case "order-touch":
		lo, hi := window(s)
		for _, o := range in.Orders {
			for _, t := range touches(o, lo, hi) {
				id := firstNonEmpty(o.OrderID, o.ClientID)
				msg := fmt.Sprintf("%s %s %s %s touched (range %s-%s, now %s): check the order", o.Kind, id, o.Side, t.what, num(lo), num(hi), num(s.Last))
				if o.Tag != "" {
					msg = o.Tag + " " + msg
				}
				out.Alerts = append(out.Alerts, alert("order-touch", Action, "fill:"+o.Kind+":"+id+t.leg, msg, cooldown,
					map[string]any{"kind": o.Kind, "order_id": o.OrderID, "client_order_id": o.ClientID, "tag": o.Tag, "side": o.Side,
						"order_type": o.OrdType, "touched": t.what, "price": t.price, "low": lo, "high": hi, "last": s.Last}))
			}
		}
	case "news-risk":
		for _, item := range in.News {
			if !slices.Contains(riskNews, item.Class.Category) {
				continue
			}
			sum := sha256.Sum256([]byte(item.Article.URL))
			id := hex.EncodeToString(sum[:8])
			out.Alerts = append(out.Alerts, alert("news-risk", Action, "news:"+id,
				fmt.Sprintf("%s news: %s (%s)", item.Class.Category, clip(item.Article.Title, 160), item.Article.Source), newsCooldown,
				map[string]any{"category": item.Class.Category, "title": clip(item.Article.Title, 160), "source": item.Article.Source,
					"url": item.Article.URL, "published": time.UnixMilli(item.Article.PublishedMS).UTC().Format(time.RFC3339)}))
		}
	case "range-swing":
		trips, swings := roundTrips(s.H1, d.A/100, d.Period)
		perDay := trips / (float64(d.Period) / 24)
		if perDay >= d.B {
			day := s.Now.UTC().Format(time.DateOnly)
			out.Alerts = append(out.Alerts, alert("range-swing", Info, "range:"+day,
				fmt.Sprintf("%.1f round trips of %s%% a day over %dh, now %s", perDay, num(d.A), d.Period, num(s.Last)), spikeCooldown,
				map[string]any{"round_trips_per_day": perDay, "swings": swings, "step_pct": d.A, "hours": d.Period}))
		}
	default:
		return out, fmt.Errorf("unknown detector %q", d.Name)
	}
	return out, nil
}

// closed is a daily candle's closing time, as text and as a key. watch.py
// names the candle by its opening day instead: OKX's daily candle closing
// on 21 Dec at 16:00 UTC is its 20 Dec.
func closed(b Bar) (string, string) {
	at := time.UnixMilli(b.OpenMS).Add(24 * time.Hour).UTC()
	return at.Format("2006-01-02 15:04 UTC"), at.Format("2006-01-02T15")
}

type touch struct {
	what, leg string
	price     float64
}

// touches reports which prices of an open order the range reached: a
// limit order's price, a trigger, or a TP/SL leg. Trailing stops follow
// the market and are skipped.
func touches(o datastore.JournalOrder, lo, hi float64) []touch {
	val := func(s string) (float64, bool) {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return v, err == nil && v > 0
	}
	var out []touch
	if o.Kind == "order" {
		if p, ok := val(o.Price); ok && (o.Side == "buy" && lo <= p || o.Side == "sell" && hi >= p) {
			out = append(out, touch{"@ " + num(p), "", p})
		}
		return out
	}
	if o.OrdType == "move_order_stop" {
		return nil
	}
	tp, hasTP := val(o.TPTrigger)
	sl, hasSL := val(o.SLTrigger)
	if hasTP || hasSL {
		// A sell's take-profit is above the price and its stop below; a
		// buy's the reverse.
		if hasTP && (o.Side == "sell" && hi >= tp || o.Side == "buy" && lo <= tp) {
			out = append(out, touch{"take-profit " + num(tp), ":tp", tp})
		}
		if hasSL && (o.Side == "sell" && lo <= sl || o.Side == "buy" && hi >= sl) {
			out = append(out, touch{"stop-loss " + num(sl), ":sl", sl})
		}
		return out
	}
	if t, ok := val(o.TriggerPrice); ok && lo <= t && t <= hi {
		out = append(out, touch{"trigger " + num(t), "", t})
	}
	return out
}

// roundTrips counts the legs of at least step on the closes of the last
// hours of closed hourly candles: the first move of step from the start,
// then each turn of step back from the extreme reached since. Two legs
// make a round trip.
func roundTrips(h1 []Bar, step float64, hours int) (float64, int) {
	if len(h1) < 2 {
		return 0, 0
	}
	closed := h1[:len(h1)-1]
	closed = closed[max(0, len(closed)-hours):]
	legs, dir := 0, 0
	ext := closed[0].Close
	for _, b := range closed[1:] {
		c := b.Close
		switch {
		case dir == 0 && c >= ext*(1+step), dir == -1 && c >= ext*(1+step):
			legs, dir, ext = legs+1, 1, c
		case dir == 0 && c <= ext*(1-step), dir == 1 && c <= ext*(1-step):
			legs, dir, ext = legs+1, -1, c
		case dir == 1 && c > ext, dir == -1 && c < ext:
			ext = c
		}
	}
	return float64(legs) / 2, legs
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
