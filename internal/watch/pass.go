package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/news"
)

// Source supplies a pass with public market data, the open orders of the
// local journal and the local news. It never needs a key.
type Source interface {
	// Window returns the count closed candles ending at the last close at
	// or before asOf, oldest first; slots OKX does not return are missing.
	Window(ctx context.Context, inst, frame string, count int, asOf time.Time) ([]Bar, error)
	// Last returns the last traded prices it knows, by instrument.
	Last(ctx context.Context, insts []string) (map[string]float64, error)
	// Orders returns the journal's open orders.
	Orders(ctx context.Context) ([]datastore.JournalOrder, error)
	// News returns, by base asset, the articles available in [since, asOf].
	News(ctx context.Context, assets []string, since, asOf int64) (map[string][]news.Item, error)
}

// Retention of the watch tables.
const (
	KeepEvents = 90 * 24 * time.Hour
	keepKeys   = 8 * 24 * time.Hour
	// candles of each series a pass reads, as watch.py: 99 closed and the
	// period in progress.
	history   = 99
	firstScan = 15 * time.Minute
)

// sinceKey holds an instrument's last successful pass: its next touches
// start there, so that a failed read never skips candles.
func sinceKey(inst string) string { return "since:" + inst }

// Report is the result of one pass.
type Report struct {
	At          time.Time   `json:"at"`
	Entries     int         `json:"entries"`
	Active      int         `json:"active"`
	Instruments int         `json:"instruments"`
	Expired     []string    `json:"expired,omitempty"`
	Events      []EventView `json:"events"`
	Actions     int         `json:"actions"`
	Errors      []string    `json:"errors,omitempty"`
}

// EventView is an event with its data as JSON.
type EventView struct {
	datastore.WatchEvent
	Time string          `json:"time"`
	Data json.RawMessage `json:"data"`
}

// View formats stored events.
func View(list []datastore.WatchEvent) []EventView {
	out := make([]EventView, len(list))
	for i, e := range list {
		raw := json.RawMessage(e.Data)
		if !json.Valid(raw) {
			raw = json.RawMessage("{}")
		}
		out[i] = EventView{WatchEvent: e, Time: time.UnixMilli(e.TsMS).UTC().Format(time.RFC3339), Data: raw}
	}
	return out
}

// Load returns the watch list, parsed, by ID.
func Load(ctx context.Context, store *datastore.Store) ([]Entry, error) {
	rows, err := store.WatchEntries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(rows))
	for _, w := range rows {
		e, err := Parse(w)
		if err != nil {
			e.LastError = err.Error()
		}
		out = append(out, e)
	}
	return out, nil
}

// Add validates and stores an entry, within the watch list limit, and logs
// the change under origin. It reports whether an entry was replaced.
func Add(ctx context.Context, store *datastore.Store, e Entry, replace bool, origin string) (bool, error) {
	list, err := store.WatchEntries(ctx)
	if err != nil {
		return false, err
	}
	exists := slices.ContainsFunc(list, func(w datastore.WatchEntry) bool { return w.ID == e.ID })
	if !exists && len(list) >= MaxEntries {
		return false, fmt.Errorf("the watch list holds %d entries, the limit", MaxEntries)
	}
	if exists && !replace {
		return false, fmt.Errorf("entry %s exists: remove it or replace it", e.ID)
	}
	return store.AddWatchEntry(ctx, e.WatchEntry, replace, origin)
}

type needs struct {
	daily   map[string]int
	news    bool
	plugins bool
}

// Run makes one pass: it prunes expired entries and old events, reads the
// data each active entry needs, runs its detectors and records the new
// events. A failing instrument or detector is reported and the others go on.
func Run(ctx context.Context, store *datastore.Store, src Source, now time.Time) (Report, error) {
	r := Report{At: now.UTC(), Events: []EventView{}}
	expired, err := store.PruneWatch(ctx, now, KeepEvents, keepKeys)
	if err != nil {
		return r, err
	}
	r.Expired = expired
	entries, err := Load(ctx, store)
	if err != nil {
		return r, err
	}
	r.Entries = len(entries)

	var active []Entry
	for _, e := range entries {
		if !e.Paused && len(e.Specs) > 0 && !e.Expired(now) {
			active = append(active, e)
		}
	}
	r.Active = len(active)
	if len(active) == 0 {
		return r, nil
	}

	// Open orders feed order-touch, and name the instruments of a * entry.
	var orders map[string][]datastore.JournalOrder
	if slices.ContainsFunc(active, func(e Entry) bool {
		return slices.ContainsFunc(e.Specs, func(d Detector) bool { return d.Name == "order-touch" })
	}) {
		list, err := src.Orders(ctx)
		if err != nil {
			r.Errors = append(r.Errors, "journal: "+err.Error())
		}
		orders = map[string][]datastore.JournalOrder{}
		for _, o := range list {
			if touchable(o) {
				orders[o.Instrument] = append(orders[o.Instrument], o)
			}
		}
	}
	// What each instrument needs.
	want := map[string]*needs{}
	add := func(inst string) *needs {
		if want[inst] == nil {
			want[inst] = &needs{daily: map[string]int{}}
		}
		return want[inst]
	}
	for _, e := range active {
		insts := []string{e.Instrument}
		if e.Instrument == AllOrders {
			insts = insts[:0]
			for inst := range orders {
				insts = append(insts, inst)
			}
		}
		for _, inst := range insts {
			n := add(inst)
			for _, d := range e.Specs {
				if frame, count := d.dailyNeed(); count > 0 {
					n.daily[frame] = max(n.daily[frame], count)
				}
				n.news = n.news || d.Name == "news-risk"
				n.plugins = n.plugins || d.Name == PluginDetector
			}
		}
	}
	insts := make([]string, 0, len(want))
	for inst := range want {
		insts = append(insts, inst)
	}
	sort.Strings(insts)
	r.Instruments = len(insts)

	last, err := src.Last(ctx, insts)
	reason := ""
	if err != nil {
		reason = err.Error()
		r.Errors = append(r.Errors, "tickers: "+err.Error())
		last = map[string]float64{}
	}
	snaps := map[string]Snapshot{}
	failed := map[string]string{}
	var assets []string
	for _, inst := range insts {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		since := now.Add(-firstScan).UnixMilli()
		if raw, ok, err := store.WatchState(ctx, sinceKey(inst)); err != nil {
			return r, err
		} else if v, err := strconv.ParseInt(raw, 10, 64); ok && err == nil && v < now.UnixMilli() {
			since = v
		}
		s, err := snapshot(ctx, src, inst, want[inst], last[inst], since, now)
		if err != nil {
			failed[inst] = err.Error()
			r.Errors = append(r.Errors, inst+": "+err.Error())
			continue
		}
		snaps[inst] = s
		if want[inst].news {
			assets = append(assets, base(inst))
		}
	}
	var articles map[string][]news.Item
	if len(assets) > 0 {
		if articles, err = src.News(ctx, assets, now.Add(-newsWindow).UnixMilli(), now.UnixMilli()); err != nil {
			r.Errors = append(r.Errors, "news: "+err.Error())
		}
	}

	var alerts []Alert
	state := map[string]string{}
	runs := 0
	for _, e := range active {
		var problems []string
		insts := []string{e.Instrument}
		if e.Instrument == AllOrders {
			insts = insts[:0]
			for inst := range orders {
				insts = append(insts, inst)
			}
			sort.Strings(insts)
		}
		for _, inst := range insts {
			s, ok := snaps[inst]
			if !ok {
				if msg, bad := failed[inst]; bad {
					problems = append(problems, inst+": "+msg)
				}
				continue
			}
			m := Measure(s)
			for _, d := range e.Specs {
				key := "entry:" + e.ID + ":" + d.String() + ":" + inst
				prev, found, err := store.WatchState(ctx, key)
				if err != nil {
					return r, err
				}
				if d.Name == PluginDetector && d.Severity != "" {
					// The severity is no part of a plugin's state: a change
					// of it must not start the plugin over. Up to 1.3.0-beta
					// the state was stored with it.
					key = "entry:" + e.ID + ":" + PluginDetector + ":" + d.Plugin + ":" + inst
					kept, ok, err := store.WatchState(ctx, key)
					if err != nil {
						return r, err
					}
					if ok || !found {
						prev = kept
					}
				}
				var out Output
				switch d.Name {
				case PluginDetector:
					if runs >= maxPluginRuns {
						err = fmt.Errorf("skipped, more than %d plugin runs in a pass", maxPluginRuns)
						break
					}
					runs++
					out, err = runPlugin(ctx, src, d, e, s, prev)
					if ctx.Err() != nil {
						return r, ctx.Err()
					}
				default:
					in := Input{Entry: e, Snapshot: s, Metrics: m, State: prev}
					switch d.Name {
					case "order-touch":
						in.Orders = orders[inst]
					case "news-risk":
						in.News = articles[base(inst)]
					}
					out, err = Evaluate(d, in)
				}
				if err != nil {
					problems = append(problems, d.String()+": "+err.Error())
					continue
				}
				alerts = append(alerts, out.Alerts...)
				if out.State != "" {
					state[key] = out.State
				}
			}
		}
		if err := store.WatchPassed(ctx, e.ID, now, clip(strings.Join(problems, "; "), 500)); err != nil {
			return r, err
		}
	}
	blind, err := loadBlind(ctx, store)
	if err != nil {
		return r, err
	}
	told, blind := blind.track(insts, failed, last, reason, now)
	alerts = append(alerts, told...)
	state[blindKey] = data(blind)
	var pace [2]int64
	if raw, _, err := store.WatchState(ctx, passesKey); err != nil {
		return r, err
	} else if json.Unmarshal([]byte(raw), &pace) != nil || pace[1] != now.UnixMilli() {
		state[passesKey] = data([2]int64{pace[1], now.UnixMilli()})
	}
	events, err := store.RecordWatch(ctx, alerts, now)
	if err != nil {
		return r, err
	}
	r.Events = View(events)
	for _, e := range events {
		if e.Severity == Action {
			r.Actions++
		}
	}
	for inst := range snaps {
		state[sinceKey(inst)] = strconv.FormatInt(now.UnixMilli(), 10)
	}
	return r, store.SetWatchState(ctx, state, now)
}

// touchable keeps the open orders whose price can be reached: placed and
// not paused.
func touchable(o datastore.JournalOrder) bool {
	switch o.State {
	case "live", "partially_filled", "partially_effective":
		return bars.SpotUSDT.MatchString(o.Instrument)
	}
	return false
}

func base(inst string) string { b, _, _ := strings.Cut(inst, "-"); return b }

// snapshot reads one instrument's candles and adds the periods in
// progress: a 5-minute candle at the last price, and the hour so far built
// from its closed 5-minute candles. A missing slot repeats the previous
// close without volume, so that positions keep their time.
func snapshot(ctx context.Context, src Source, inst string, n *needs, last float64, since int64, now time.Time) (Snapshot, error) {
	s := Snapshot{Instrument: inst, Since: since, Now: now, Daily: map[string][]Bar{}}
	m5, err := grid(ctx, src, inst, "5m", history, now)
	if err != nil {
		return s, err
	}
	h1, err := grid(ctx, src, inst, "1h", history, now)
	if err != nil {
		return s, err
	}
	if last <= 0 {
		last = m5[len(m5)-1].Close
	}
	s.Last = last
	open5 := bars.LastClose(now, "5m").UnixMilli()
	s.M5 = append(m5, Bar{OpenMS: open5, Open: last, High: last, Low: last, Close: last})
	hour := Bar{OpenMS: bars.LastClose(now, "1h").UnixMilli(), Close: last, High: last, Low: last, Open: last}
	first := true
	for _, b := range m5 {
		if b.OpenMS < hour.OpenMS {
			continue
		}
		if first {
			hour.Open, first = b.Open, false
		}
		hour.High, hour.Low = max(hour.High, b.High), min(hour.Low, b.Low)
		hour.VolumeQuote += b.VolumeQuote
	}
	s.H1 = append(h1, hour)
	for frame, count := range n.daily {
		d, err := src.Window(ctx, inst, frame, count, now)
		if err != nil {
			return s, err
		}
		s.Daily[frame] = d
	}
	if n.plugins {
		if s.Long, err = deepen(ctx, src, s); err != nil {
			return s, err
		}
	}
	return s, nil
}

// grid reads count closed candles and fills missing slots. More than a
// tenth missing, or the latest missing, is an error.
func grid(ctx context.Context, src Source, inst, frame string, count int, now time.Time) ([]Bar, error) {
	got, err := src.Window(ctx, inst, frame, count, now)
	if err != nil {
		return nil, err
	}
	step := bars.Steps[frame].Milliseconds()
	end := bars.LastClose(now, frame).UnixMilli()
	start := end - int64(count)*step
	by := map[int64]Bar{}
	for _, b := range got {
		by[b.OpenMS] = b
	}
	if _, ok := by[end-step]; !ok {
		return nil, fmt.Errorf("the last closed %s candle is not available yet", frame)
	}
	out := make([]Bar, 0, count)
	missing := 0
	var prev *Bar
	for at := start; at < end; at += step {
		b, ok := by[at]
		if !ok {
			missing++
			if prev == nil {
				continue
			}
			b = Bar{OpenMS: at, Open: prev.Close, High: prev.Close, Low: prev.Close, Close: prev.Close}
		}
		out = append(out, b)
		prev = &out[len(out)-1]
	}
	if missing*10 > count {
		return nil, fmt.Errorf("%d of %d %s candles missing", missing, count, frame)
	}
	if len(out) == 0 {
		return nil, errors.New("no candles")
	}
	return out, nil
}
