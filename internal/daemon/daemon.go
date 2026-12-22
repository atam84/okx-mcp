// Package daemon collects public market data into the local data store on a
// schedule. It holds no key and never sends an order: it only reads public
// OKX endpoints and writes the store of one environment.
package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/indicators"
	"okx-mcp/internal/okx"
)

// LeaseName is the store lease held while a daemon runs.
const LeaseName = "daemon"

const statusKey = "daemon:collectors"

// window is the number of closed periods each pass keeps complete per series:
// the get_candles maximum. Deeper history comes from okx-mcp data backfill.
const window = 600

// Market is the public part of the OKX client the daemon uses.
type Market interface {
	bars.Fetcher
	Tickers(ctx context.Context, instType string) ([]okx.Ticker, error)
}

// Config describes one daemon. Zero durations disable news and pruning.
type Config struct {
	Store       *datastore.Store
	Market      Market
	Instruments []string
	Timeframes  []string
	Tickers     bool
	// Indicators keeps the indicators of the collected candles in the store.
	Indicators   bool
	Interval     time.Duration
	NewsInterval time.Duration
	// SyncNews collects public news into the news database; nil disables it.
	SyncNews  func(context.Context) (int, error)
	Retention datastore.Retention
	// Watch makes one pass of the watch list with the daemon's spaced
	// market, every WatchInterval; nil disables it.
	Watch         func(ctx context.Context, m Market, now time.Time) Collector
	WatchInterval time.Duration
	// RequestGap spaces every OKX request of the daemon.
	RequestGap time.Duration
	Owner      string
	PID        int
	Now        func() time.Time
	Log        *log.Logger
}

// Collector is the last run of one collector, kept in the store for status.
type Collector struct {
	At       time.Time `json:"last_run"`
	OK       bool      `json:"ok"`
	Added    int       `json:"added"`
	Deleted  int64     `json:"deleted,omitempty"`
	Requests int       `json:"requests"`
	Errors   []string  `json:"errors,omitempty"`
}

// Collectors reads the last runs recorded in the store.
func Collectors(ctx context.Context, store *datastore.Store) (map[string]Collector, error) {
	raw, ok, err := store.Meta(ctx, statusKey)
	if err != nil || !ok {
		return nil, err
	}
	out := map[string]Collector{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, errors.New("invalid daemon status")
	}
	return out, nil
}

// spacer keeps a minimum gap between requests, shared by all collectors.
type spacer struct {
	mu   sync.Mutex
	next time.Time
	gap  time.Duration
	n    int
}

func (s *spacer) wait(ctx context.Context) error {
	s.mu.Lock()
	now := time.Now()
	at := s.next
	if at.Before(now) {
		at = now
	}
	s.next = at.Add(s.gap)
	s.n++
	s.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Until(at)):
		return nil
	}
}

func (s *spacer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

// maxFailures is the number of requests without any answer from OKX, one
// after the other, that ends the requests of a pass.
const maxFailures = 3

// breaker keeps a pass short when OKX does not answer: each request waits 15
// seconds, and a pass over a hundred series would last half an hour while
// the watch waits for its turn.
type breaker struct {
	mu   sync.Mutex
	n    int
	last error
}

func (b *breaker) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.n, b.last = 0, nil
}

func (b *breaker) open() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n < maxFailures {
		return nil
	}
	return fmt.Errorf("OKX does not answer, other requests of this pass skipped: %w", b.last)
}

func (b *breaker) note(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var lost *okx.TransportError
	if errors.As(err, &lost) {
		b.n, b.last = b.n+1, err
	} else {
		b.n = 0
	}
}

type spaced struct {
	Market
	s *spacer
	b *breaker
}

func (m spaced) ready(ctx context.Context) error {
	if err := m.b.open(); err != nil {
		return err
	}
	return m.s.wait(ctx)
}

func (m spaced) HistoryCandles(ctx context.Context, inst, bar string, after int64, limit int) ([]okx.Candle, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	rows, err := m.Market.HistoryCandles(ctx, inst, bar, after, limit)
	m.b.note(err)
	return rows, err
}

func (m spaced) Tickers(ctx context.Context, instType string) ([]okx.Ticker, error) {
	if err := m.ready(ctx); err != nil {
		return nil, err
	}
	rows, err := m.Market.Tickers(ctx, instType)
	m.b.note(err)
	return rows, err
}

type runner struct {
	Config
	market  spaced
	status  map[string]Collector
	lease   datastore.Lease
	ttl     time.Duration
	renewed time.Time
	lost    error
	// computed holds the series whose whole history has its indicators.
	computed map[string]bool
}

// renew keeps the lease alive during a long pass: a daemon with many pairs
// must not lose it to a second daemon while it is still collecting.
func (r *runner) renew(ctx context.Context) error {
	if time.Since(r.renewed) < r.ttl/3 {
		return nil
	}
	if err := r.Store.AcquireLease(ctx, LeaseName, r.lease, r.Now()); err != nil {
		return err
	}
	r.renewed = time.Now()
	return nil
}

// Run holds the lease and collects until ctx ends, or once. With once, the
// error reports a failed collector.
func Run(ctx context.Context, c Config, once bool) error {
	if c.Store == nil || c.Market == nil || c.Interval <= 0 || c.Owner == "" {
		return errors.New("daemon needs a store, a market source, an interval and an owner")
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.Log == nil {
		c.Log = log.New(nopWriter{}, "", 0)
	}
	r := &runner{Config: c, market: spaced{c.Market, &spacer{gap: c.RequestGap}, &breaker{}}, computed: map[string]bool{}}
	var err error
	if r.status, err = Collectors(ctx, c.Store); err != nil {
		return err
	}
	if r.status == nil {
		r.status = map[string]Collector{}
	}
	r.ttl = max(3*c.Interval, 2*time.Minute)
	r.lease = datastore.Lease{Owner: c.Owner, PID: c.PID, TTL: r.ttl.String()}
	if err := c.Store.AcquireLease(ctx, LeaseName, r.lease, c.Now()); err != nil {
		return err
	}
	defer func() {
		// Release even after cancellation, so that a restart is immediate.
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := c.Store.ReleaseLease(release, LeaseName, c.Owner); err != nil {
			c.Log.Printf("cannot release the lease: %v", err)
		}
	}()
	for {
		r.renewed = time.Time{}
		if err := r.renew(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("lease lost: %w", err)
		}
		failed := r.pass(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(r.lost, datastore.ErrLeaseHeld) {
			return fmt.Errorf("lease lost: %w", r.lost)
		}
		if once {
			if len(failed) > 0 {
				return fmt.Errorf("collector failed: %s", strings.Join(failed, ", "))
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(c.Interval):
		}
	}
}

type nopWriter struct{}

func (nopWriter) Write(p []byte) (int, error) { return len(p), nil }

// due reports whether a periodic collector should run now.
func (r *runner) due(name string, every time.Duration, now time.Time) bool {
	last, ok := r.status[name]
	return every > 0 && (!ok || now.Sub(last.At) >= every)
}

func (r *runner) pass(ctx context.Context) []string {
	now := r.Now()
	r.market.b.reset()
	runs := map[string]func(context.Context, time.Time) Collector{}
	if len(r.Instruments) > 0 && len(r.Timeframes) > 0 {
		runs["candles"] = r.candles
	}
	if r.Indicators && len(r.Instruments) > 0 {
		runs["indicators"] = r.indicators
	}
	if r.Tickers && len(r.Instruments) > 0 {
		runs["tickers"] = r.tickers
	}
	if r.SyncNews != nil && r.due("news", r.NewsInterval, now) {
		runs["news"] = r.news
	}
	if len(r.Retention) > 0 && r.due("prune", time.Hour, now) {
		runs["prune"] = r.prune
	}
	if r.Watch != nil && r.due("watch", r.WatchInterval, now) {
		runs["watch"] = func(ctx context.Context, now time.Time) Collector { return r.Watch(ctx, r.market, now) }
	}
	names := make([]string, 0, len(runs))
	for name := range runs {
		names = append(names, name)
	}
	sort.Strings(names)
	var failed, summary []string
	for _, name := range names {
		before := r.market.s.count()
		c := runs[name](ctx, now)
		if ctx.Err() != nil {
			return nil
		}
		c.At, c.OK, c.Requests = now.UTC(), len(c.Errors) == 0, r.market.s.count()-before
		r.status[name] = c
		if !c.OK {
			failed = append(failed, name)
			r.Log.Printf("%s: %s", name, strings.Join(c.Errors, "; "))
		}
		if c.Added > 0 {
			summary = append(summary, fmt.Sprintf("%s +%d", name, c.Added))
		}
		if c.Deleted > 0 {
			summary = append(summary, fmt.Sprintf("%s -%d", name, c.Deleted))
		}
	}
	if len(summary) > 0 {
		r.Log.Printf("stored %s", strings.Join(summary, ", "))
	}
	if raw, err := json.Marshal(r.status); err == nil {
		if err = r.Store.SetMeta(ctx, statusKey, string(raw)); err != nil && ctx.Err() == nil {
			r.Log.Printf("cannot record the status: %v", err)
		}
	}
	return failed
}

// candles keeps the last closed periods of every series complete. Only the
// missing slots are requested; stored candles never change.
func (r *runner) candles(ctx context.Context, now time.Time) Collector {
	var c Collector
	for _, inst := range r.Instruments {
		if err := r.renew(ctx); err != nil {
			r.lost = err
			c.Errors = append(c.Errors, "lease: "+err.Error())
			return c
		}
		for _, frame := range r.Timeframes {
			if ctx.Err() != nil {
				return c
			}
			step := bars.Steps[frame]
			end := bars.LastClose(now, frame)
			start := end.Add(-window * step)
			have, err := r.Store.Candles(ctx, inst, frame, start.UnixMilli(), end.UnixMilli())
			if err == nil {
				var fresh []okx.Candle
				fresh, err = bars.Fill(ctx, r.market, inst, frame, start.UnixMilli(), end.UnixMilli(), have, window/300+1, nil)
				var conflict *bars.ConflictError
				if errors.As(err, &conflict) {
					if _, stored := have[conflict.Received.OpenMS]; stored {
						_ = r.Store.RecordConflict(ctx, inst, frame, conflict.Stored, conflict.Received, "daemon", now)
					}
				}
				if err == nil {
					var added int
					var conflicts []datastore.Conflict
					added, conflicts, err = r.Store.PutCandles(ctx, inst, frame, fresh, "daemon", now)
					c.Added += added
					if err == nil && len(conflicts) > 0 {
						err = fmt.Errorf("conflicting candles at %d", conflicts[0].Received.OpenMS)
					}
				}
			}
			if err != nil {
				c.Errors = append(c.Errors, fmt.Sprintf("%s %s: %v", inst, frame, err))
			}
		}
	}
	return c
}

// indicators computes the missing indicators of the collected series, right
// after the candles: of their whole stored history at the first pass, then
// of the candles whose window the candles collector keeps complete.
func (r *runner) indicators(ctx context.Context, now time.Time) Collector {
	var c Collector
	for _, inst := range r.Instruments {
		if err := r.renew(ctx); err != nil {
			r.lost = err
			c.Errors = append(c.Errors, "lease: "+err.Error())
			return c
		}
		for _, frame := range r.Timeframes {
			if ctx.Err() != nil {
				return c
			}
			if !slices.Contains(indicators.Frames, frame) {
				continue
			}
			end, from := bars.LastClose(now, frame), int64(0)
			if r.computed[inst+" "+frame] {
				from = end.Add(-(window - indicators.Window) * bars.Steps[frame]).UnixMilli()
			}
			n, err := r.Store.UpdateIndicators(ctx, inst, frame, from, end.UnixMilli())
			c.Added += n
			if err != nil {
				c.Errors = append(c.Errors, fmt.Sprintf("%s %s: %v", inst, frame, err))
				continue
			}
			r.computed[inst+" "+frame] = true
		}
	}
	return c
}

// tickers stores one snapshot of each watched pair, from a single request.
func (r *runner) tickers(ctx context.Context, _ time.Time) Collector {
	var c Collector
	all, err := r.market.Tickers(ctx, "SPOT")
	if err != nil {
		c.Errors = []string{err.Error()}
		return c
	}
	wanted := map[string]bool{}
	for _, inst := range r.Instruments {
		wanted[inst] = true
	}
	var keep []okx.Ticker
	for _, t := range all {
		if wanted[t.InstID] {
			keep = append(keep, t)
			delete(wanted, t.InstID)
		}
	}
	if c.Added, err = r.Store.PutTickers(ctx, keep); err != nil {
		c.Errors = []string{err.Error()}
	}
	for inst := range wanted {
		c.Errors = append(c.Errors, inst+": no ticker")
	}
	sort.Strings(c.Errors)
	return c
}

func (r *runner) news(ctx context.Context, _ time.Time) Collector {
	var c Collector
	if err := r.market.s.wait(ctx); err != nil {
		return c
	}
	n, err := r.SyncNews(ctx)
	c.Added = n
	if err != nil {
		c.Errors = []string{err.Error()}
	}
	return c
}

func (r *runner) prune(ctx context.Context, now time.Time) Collector {
	var c Collector
	counts, err := r.Store.Prune(ctx, r.Retention, now)
	if err != nil {
		c.Errors = []string{err.Error()}
	}
	for _, n := range counts {
		c.Deleted += n
	}
	return c
}
