// Package marketdata collects the public market data that a plugin declares
// in its manifest: candles from the local data store, completed from OKX,
// tickers, instrument states and local news. It never reads an account.
package marketdata

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	plugin "github.com/atam84/okx-mcp/sdk/go"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/news"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/pluginmanager"
)

// Exchange is the public part of the OKX client the supplier uses.
type Exchange interface {
	bars.Fetcher
	Instruments(ctx context.Context, instType string) ([]okx.Instrument, error)
	Tickers(ctx context.Context, instType string) ([]okx.Ticker, error)
}

// Supplier implements pluginmanager.Supplier.
type Supplier struct {
	Exchange Exchange
	// Store opens or returns the local data store of the environment.
	Store func(context.Context) (*datastore.Store, error)
	// News opens the local news database read-only; nil skips news.
	News func() (*news.Store, error)
	// Unlocks reads the local unlock calendar, and whether an imported
	// source covers the whole window; nil skips unlocks.
	Unlocks func(ctx context.Context, assets []string, from, to time.Time) (map[string][]plugin.Unlock, bool, error)
	Now     func() time.Time
	// PageGap spaces OKX requests to stay inside the public rate limits.
	PageGap time.Duration
	// Lock, when set, serializes candle writes with other readers of the
	// same store in this process.
	Lock sync.Locker
	// MaxPages, when positive, bounds the OKX requests of one Window call;
	// the candles still missing stay missing until the next call.
	MaxPages int
}

// Request is what the caller asked for, from the reserved input fields.
type Request struct {
	Instruments []string
	Top         int
	Days        int
	AsOf        time.Time
	Offline     bool
}

const (
	newsPerAsset = 20
	titleMax     = 200
	rateRetries  = 5
	earliestAsOf = 2019
)

var categories = map[string]string{"1": "crypto", "3": "stocks", "4": "commodities", "5": "forex", "6": "bonds"}

// ParseRequest reads the reserved fields instruments, top, days, as_of and
// offline from a plugin's input, within the manifest's bounds.
func ParseRequest(d pluginmanager.DataRequests, in map[string]any, now time.Time) (Request, error) {
	r := Request{AsOf: now.UTC()}
	if raw, ok := in["instruments"]; ok {
		list, ok := raw.([]any)
		if !ok {
			return r, errors.New("instruments must be a list of Spot USDT pairs")
		}
		for _, v := range list {
			s, ok := v.(string)
			s = strings.ToUpper(strings.TrimSpace(s))
			if !ok || !bars.SpotUSDT.MatchString(s) || s == "USDT-USDT" {
				return r, errors.New("instruments must be Spot USDT pairs such as BTC-USDT")
			}
			if !slices.Contains(r.Instruments, s) {
				r.Instruments = append(r.Instruments, s)
			}
		}
	}
	whole := func(key string, low, high int) (int, bool, error) {
		raw, ok := in[key]
		if !ok {
			return 0, false, nil
		}
		f, isNumber := raw.(float64)
		if !isNumber || f != math.Trunc(f) || f < float64(low) || f > float64(high) {
			return 0, true, fmt.Errorf("%s must be a whole number from %d to %d", key, low, high)
		}
		return int(f), true, nil
	}
	top, set, err := whole("top", 0, d.Universe.Max)
	if err != nil {
		return r, err
	}
	r.Top = top
	if !set && len(r.Instruments) == 0 {
		r.Top = d.Universe.DefaultTop
	}
	if len(r.Instruments)+r.Top == 0 {
		return r, errors.New("give instruments or a top count")
	}
	if len(r.Instruments)+r.Top > d.Universe.Max {
		return r, fmt.Errorf("instruments plus top exceed %d", d.Universe.Max)
	}
	if c := d.Candles; c != nil {
		days, set, err := whole("days", 1, c.MaxDays)
		if err != nil {
			return r, err
		}
		r.Days = c.DefaultDays
		if set {
			r.Days = days
		}
	}
	if raw, ok := in["as_of"]; ok {
		s, _ := raw.(string)
		at, err := time.Parse(time.RFC3339, s)
		if err != nil || at.After(now) || at.Year() < earliestAsOf {
			return r, errors.New("as_of must be an RFC 3339 time, not in the future")
		}
		r.AsOf = at.UTC()
	}
	if raw, ok := in["offline"]; ok {
		b, isBool := raw.(bool)
		if !isBool {
			return r, errors.New("offline must be true or false")
		}
		r.Offline = b
	}
	if r.Offline && r.Top > 0 {
		return r, errors.New("offline needs explicit instruments: the volume ranking reads OKX")
	}
	return r, nil
}

// Supply collects the declared data and returns the JSON of a plugin.Market.
func (s Supplier) Supply(ctx context.Context, _ string, d pluginmanager.DataRequests, in map[string]any) ([]byte, error) {
	now := s.Now().UTC()
	r, err := ParseRequest(d, in, now)
	if err != nil {
		return nil, err
	}
	m, err := s.collect(ctx, d, r, now)
	if err != nil {
		return nil, err
	}
	return json.Marshal(m)
}

type listing struct {
	inst   okx.Instrument
	ticker *okx.Ticker
}

func (s Supplier) collect(ctx context.Context, d pluginmanager.DataRequests, r Request, now time.Time) (plugin.Market, error) {
	m := plugin.Market{AsOf: r.AsOf, GeneratedAt: now, Days: r.Days, Offline: r.Offline,
		Instruments: []plugin.MarketInstrument{}, Unavailable: []plugin.Unavailable{}, Notes: []string{}}
	known := map[string]*listing{}
	if !r.Offline {
		list, err := s.Exchange.Instruments(ctx, okx.InstSpot)
		if err != nil {
			return m, fmt.Errorf("cannot read Spot instruments: %w", err)
		}
		for _, inst := range list {
			if inst.QuoteCcy == "USDT" {
				known[inst.InstID] = &listing{inst: inst}
			}
		}
		if d.Tickers || r.Top > 0 {
			tickers, err := s.Exchange.Tickers(ctx, okx.InstSpot)
			if err != nil {
				return m, fmt.Errorf("cannot read Spot tickers: %w", err)
			}
			for i := range tickers {
				if l := known[tickers[i].InstID]; l != nil {
					l.ticker = &tickers[i]
				}
			}
		}
		if r.AsOf.Before(now.Add(-time.Hour)) {
			m.Notes = append(m.Notes, "tickers, instrument states and the volume ranking are current, not as of as_of")
		}
	}
	universe := slices.Clone(r.Instruments)
	if r.Top > 0 {
		universe = append(universe, ranking(known, d.Universe.SkipAssets, universe, r.Top)...)
	}
	for _, id := range universe {
		base, _, _ := strings.Cut(id, "-")
		row := plugin.MarketInstrument{Instrument: id, Base: base}
		if !r.Offline {
			l := known[id]
			if l == nil {
				m.Unavailable = append(m.Unavailable, plugin.Unavailable{Instrument: id, Reason: "unknown_instrument"})
				continue
			}
			row.Category, row.State = categories[l.inst.InstCategory], l.inst.State
			if d.Tickers {
				row.Ticker = ticker(l.ticker)
			}
		}
		m.Instruments = append(m.Instruments, row)
	}
	if d.Candles != nil {
		if err := s.candles(ctx, d.Candles.Timeframes, r, &m); err != nil {
			return m, err
		}
	}
	if d.News != nil {
		s.news(ctx, d.News.Days, r, &m)
	}
	if d.Unlocks != nil {
		s.unlocks(ctx, d.Unlocks.Days, r, &m)
	}
	return m, nil
}

// ranking returns the top live USDT pairs by 24-hour quote volume.
func ranking(known map[string]*listing, skip, taken []string, top int) []string {
	var rows []*listing
	for _, l := range known {
		if l.inst.State == "live" && l.ticker != nil && !slices.Contains(skip, l.inst.BaseCcy) && !slices.Contains(taken, l.inst.InstID) {
			rows = append(rows, l)
		}
	}
	volume := func(l *listing) float64 { v, _ := strconv.ParseFloat(string(l.ticker.VolCcy24h), 64); return v }
	slices.SortFunc(rows, func(a, b *listing) int {
		return cmp.Or(cmp.Compare(volume(b), volume(a)), strings.Compare(a.inst.InstID, b.inst.InstID))
	})
	out := []string{}
	for _, l := range rows[:min(top, len(rows))] {
		out = append(out, l.inst.InstID)
	}
	return out
}

func ticker(t *okx.Ticker) *plugin.Ticker {
	if t == nil {
		return nil
	}
	f := func(v okx.Text) float64 { x, _ := strconv.ParseFloat(string(v), 64); return x }
	out := &plugin.Ticker{Last: f(t.Last), Bid: f(t.BidPx), BidSize: f(t.BidSz), Ask: f(t.AskPx), AskSize: f(t.AskSz), Volume24hUSDT: f(t.VolCcy24h)}
	if ms, err := strconv.ParseInt(string(t.Ts), 10, 64); err == nil && ms > 0 {
		out.Time = time.UnixMilli(ms).UTC()
	}
	return out
}

func (s Supplier) candles(ctx context.Context, frames []string, r Request, m *plugin.Market) error {
	store, err := s.Store(ctx)
	if err != nil {
		return err
	}
	fetcher := patient{s.Exchange}
	for i := range m.Instruments {
		row := &m.Instruments[i]
		row.Candles = map[string]plugin.Series{}
		for _, frame := range frames {
			if err := ctx.Err(); err != nil {
				return err
			}
			count := r.Days * int(24*time.Hour/bars.Steps[frame])
			series, note, err := s.series(ctx, store, fetcher, row.Instrument, frame, r.AsOf, count, r.Offline)
			if err != nil {
				return err
			}
			if note != "" {
				m.Notes = append(m.Notes, row.Instrument+" "+frame+": "+note)
			}
			row.Candles[frame] = series
		}
	}
	return nil
}

// series reads one window from the store and, unless offline, asks OKX for
// the missing confirmed candles and stores them. A fetch failure leaves the
// slots missing and returns a note; only store failures are errors.
func (s Supplier) series(ctx context.Context, store *datastore.Store, ex bars.Fetcher, inst, frame string, asOf time.Time, count int, offline bool) (plugin.Series, string, error) {
	if s.Lock != nil {
		s.Lock.Lock()
		defer s.Lock.Unlock()
	}
	step := bars.Steps[frame]
	end := bars.LastClose(asOf, frame)
	start := end.Add(-time.Duration(count) * step)
	out := plugin.Series{Start: start, End: end, Bars: []plugin.Bar{}}
	have, err := store.Candles(ctx, inst, frame, start.UnixMilli(), end.UnixMilli())
	if err != nil {
		return out, "", err
	}
	note := ""
	if !offline {
		pause := func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(s.PageGap):
				return nil
			}
		}
		pages := count/300 + 2
		if s.MaxPages > 0 {
			pages = min(pages, s.MaxPages)
		}
		fresh, err := bars.Fill(ctx, ex, inst, frame, start.UnixMilli(), end.UnixMilli(), have, pages, pause)
		var conflict *bars.ConflictError
		switch {
		case errors.As(err, &conflict):
			if _, stored := have[conflict.Received.OpenMS]; stored {
				_ = store.RecordConflict(ctx, inst, frame, conflict.Stored, conflict.Received, "okx", s.Now())
			}
			note = "OKX returned a candle that differs from the stored one; the stored history was kept, see okx-mcp data verify"
		case err != nil:
			if ctx.Err() != nil {
				return out, "", ctx.Err()
			}
			note = "fetch from OKX failed, missing candles were left out"
		default:
			_, conflicts, err := store.PutCandles(ctx, inst, frame, fresh, "okx", s.Now())
			if err != nil {
				return out, "", fmt.Errorf("cannot persist local candle history: %w", err)
			}
			if len(conflicts) > 0 {
				note = "OKX returned a candle that differs from the stored one; the stored history was kept, see okx-mcp data verify"
			}
			for _, c := range fresh {
				if _, ok := have[c.OpenMS]; !ok {
					have[c.OpenMS] = c
					out.Fetched++
				}
			}
		}
	}
	for at := start; at.Before(end); at = at.Add(step) {
		c, ok := have[at.UnixMilli()]
		if !ok || !c.Confirmed {
			out.Missing++
			continue
		}
		f := func(v string) float64 { x, _ := strconv.ParseFloat(v, 64); return x }
		out.Bars = append(out.Bars, plugin.Bar{OpenMS: c.OpenMS, Open: f(c.Open), High: f(c.High), Low: f(c.Low), Close: f(c.Close), VolumeUSDT: f(c.QuoteVolume)})
	}
	return out, note, nil
}

// maxWindow is a year of 5-minute candles, for ladder backtests.
const maxWindow = 366 * 288

// Window reads the count closed candles of one series that end at the last
// close at or before asOf, from the store, completed from OKX and stored
// unless offline. The note reports a failed fetch or a conflict.
func (s Supplier) Window(ctx context.Context, inst, frame string, count int, asOf time.Time, offline bool) (plugin.Series, string, error) {
	if _, ok := bars.Steps[frame]; !ok || count < 1 || count > maxWindow || !bars.SpotUSDT.MatchString(inst) {
		return plugin.Series{}, "", errors.New("invalid candle window")
	}
	store, err := s.Store(ctx)
	if err != nil {
		return plugin.Series{}, "", err
	}
	return s.series(ctx, store, patient{s.Exchange}, inst, frame, asOf, count, offline)
}

// patient waits out OKX's rate-limit pauses instead of failing the scan.
type patient struct{ ex bars.Fetcher }

func (p patient) HistoryCandles(ctx context.Context, inst, bar string, after int64, limit int) ([]okx.Candle, error) {
	for try := 0; ; try++ {
		rows, err := p.ex.HistoryCandles(ctx, inst, bar, after, limit)
		var limited *okx.RateLimitError
		if !errors.As(err, &limited) || try == rateRetries {
			return rows, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Until(limited.Until) + 100*time.Millisecond):
		}
	}
}

func (s Supplier) news(ctx context.Context, days int, r Request, m *plugin.Market) {
	if s.News == nil {
		return
	}
	db, err := s.News()
	if err != nil {
		m.Notes = append(m.Notes, "local news database unavailable, news not checked")
		return
	}
	defer db.Close()
	assets := bases(m)
	found, err := db.AssetNews(ctx, assets, r.AsOf.AddDate(0, 0, -days).UnixMilli(), r.AsOf.UnixMilli(), newsPerAsset)
	if err != nil {
		m.Notes = append(m.Notes, "local news database unreadable, news not checked")
		return
	}
	m.NewsChecked = true
	for i := range m.Instruments {
		row := &m.Instruments[i]
		for _, item := range found[row.Base] {
			a := item.Article
			title := a.Title
			if utf8.RuneCountInString(title) > titleMax {
				title = string([]rune(title)[:titleMax])
			}
			row.News = append(row.News, plugin.NewsItem{Published: time.UnixMilli(a.PublishedMS).UTC(), Category: item.Class.Category,
				Tone: item.Class.Tone, Uncertain: item.Class.Uncertain, Source: a.Source, Title: title})
		}
	}
}

func (s Supplier) unlocks(ctx context.Context, days int, r Request, m *plugin.Market) {
	if s.Unlocks == nil {
		return
	}
	// A day back keeps an unlock of the last hours visible.
	found, covered, err := s.Unlocks(ctx, bases(m), r.AsOf.AddDate(0, 0, -1), r.AsOf.AddDate(0, 0, days))
	if err != nil {
		m.Notes = append(m.Notes, "local unlock calendar unavailable, unlocks not checked")
		return
	}
	if !covered {
		m.Notes = append(m.Notes, "no imported unlock calendar covers the window, unlocks not checked: import one with okx-mcp news import-unlocks")
	}
	m.UnlocksChecked = covered
	for i := range m.Instruments {
		m.Instruments[i].Unlocks = found[m.Instruments[i].Base]
	}
}

func bases(m *plugin.Market) []string {
	out := []string{}
	for _, row := range m.Instruments {
		if !slices.Contains(out, row.Base) {
			out = append(out, row.Base)
		}
	}
	return out
}

// NewsUnlocks reads the unlock calendar of the news database, read-only.
func NewsUnlocks(open func() (*news.Store, error)) func(context.Context, []string, time.Time, time.Time) (map[string][]plugin.Unlock, bool, error) {
	return func(ctx context.Context, assets []string, from, to time.Time) (map[string][]plugin.Unlock, bool, error) {
		db, err := open()
		if err != nil {
			return nil, false, err
		}
		defer db.Close()
		cal, err := db.Unlocks(ctx, assets, from, to)
		if err != nil {
			return nil, false, err
		}
		out := map[string][]plugin.Unlock{}
		value := func(s string) *float64 {
			if s == "" {
				return nil
			}
			f, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return nil
			}
			return &f
		}
		for _, u := range cal.Unlocks {
			out[u.Asset] = append(out[u.Asset], plugin.Unlock{Time: u.Time, Quantity: value(u.Quantity), PctCirculating: value(u.PctCirculating),
				Category: u.Category, Source: u.Source, Conflict: u.Conflict})
		}
		return out, cal.Checked, nil
	}
}
