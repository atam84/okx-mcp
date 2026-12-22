package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

var now = time.Date(2026, 12, 21, 12, 30, 0, 0, time.UTC)

type market struct {
	mu        sync.Mutex
	calls     map[string]int
	fail      string
	tickers   []okx.Ticker
	onTickers func(int)
}

func (m *market) HistoryCandles(_ context.Context, inst, bar string, after int64, limit int) ([]okx.Candle, error) {
	m.mu.Lock()
	m.calls[inst+" "+bar]++
	m.mu.Unlock()
	if inst == m.fail {
		return nil, errors.New("feed down")
	}
	var step int64
	for frame, b := range bars.OKX {
		if b == bar {
			step = bars.Steps[frame].Milliseconds()
		}
	}
	var rows []okx.Candle
	for i := 1; i <= limit; i++ {
		rows = append(rows, okx.Candle{OpenMS: after - int64(i)*step, Open: "1", High: "2", Low: "0.5", Close: "1.5", Volume: "3", QuoteVolume: "4.5", Confirmed: true})
	}
	return rows, nil
}

func (m *market) Tickers(context.Context, string) ([]okx.Ticker, error) {
	m.mu.Lock()
	m.calls["tickers"]++
	n := m.calls["tickers"]
	m.mu.Unlock()
	if m.onTickers != nil {
		m.onTickers(n)
	}
	return m.tickers, nil
}

func (m *market) total() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.calls {
		n += c
	}
	return n
}

func setup(t *testing.T) (*datastore.Store, *market, Config) {
	t.Helper()
	store, err := datastore.Open(context.Background(), t.TempDir(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := &market{calls: map[string]int{}, tickers: []okx.Ticker{
		{InstID: "BTC-USDT", Last: "90000", Ts: okx.Text(fmt.Sprint(now.UnixMilli()))},
		{InstID: "ETH-USDT", Last: "3000", Ts: okx.Text(fmt.Sprint(now.UnixMilli()))},
		{InstID: "DOGE-USDT", Last: "0.1", Ts: okx.Text(fmt.Sprint(now.UnixMilli()))},
	}}
	news := 0
	cfg := Config{Store: store, Market: m, Instruments: []string{"BTC-USDT", "ETH-USDT"}, Timeframes: []string{"1h", "1d_okx"},
		Tickers: true, Interval: time.Minute, NewsInterval: 15 * time.Minute, Retention: datastore.DefaultRetention,
		SyncNews: func(context.Context) (int, error) { news++; return news, nil },
		Owner:    "test", PID: 7, Now: func() time.Time { return now }}
	return store, m, cfg
}

func TestOnePassCollectsAndReleases(t *testing.T) {
	store, m, cfg := setup(t)
	ctx := context.Background()
	if err := Run(ctx, cfg, true); err != nil {
		t.Fatal(err)
	}
	for _, inst := range cfg.Instruments {
		for _, frame := range cfg.Timeframes {
			end := bars.LastClose(now, frame)
			got, err := store.Candles(ctx, inst, frame, end.Add(-window*bars.Steps[frame]).UnixMilli(), end.UnixMilli())
			if err != nil || len(got) != window {
				t.Fatalf("%s %s: %d %v", inst, frame, len(got), err)
			}
		}
	}
	// 600 slots need two pages per series, and one ticker request.
	if m.calls["BTC-USDT 1H"] != 2 || m.calls["ETH-USDT 1D"] != 2 || m.calls["tickers"] != 1 {
		t.Fatal(m.calls)
	}
	if snaps, _ := store.Tickers(ctx, "DOGE-USDT", now.Add(-time.Hour), now.Add(time.Hour)); len(snaps) != 0 {
		t.Fatal("stored an unwatched pair")
	}
	runs, err := Collectors(ctx, store)
	if err != nil || !runs["candles"].OK || runs["candles"].Added != 4*window || runs["candles"].Requests != 8 ||
		runs["tickers"].Added != 2 || runs["news"].Added != 1 || !runs["prune"].OK || !runs["news"].At.Equal(now) {
		t.Fatalf("%+v %v", runs, err)
	}
	if lease, _ := store.ReadLease(ctx, LeaseName); lease != nil {
		t.Fatal("lease kept after exit", lease)
	}
	// A complete window makes no candle request; news waits for its period.
	before := m.total()
	if err := Run(ctx, cfg, true); err != nil {
		t.Fatal(err)
	}
	runs, _ = Collectors(ctx, store)
	if m.total() != before+1 || runs["news"].Added != 1 || runs["candles"].Requests != 0 {
		t.Fatalf("second pass: %v %+v", m.calls, runs)
	}
}

func TestFailuresAreReportedPerSeries(t *testing.T) {
	store, m, cfg := setup(t)
	m.fail = "ETH-USDT"
	cfg.Tickers, cfg.SyncNews, cfg.Retention = false, nil, nil
	err := Run(context.Background(), cfg, true)
	if err == nil || !strings.Contains(err.Error(), "candles") {
		t.Fatal(err)
	}
	runs, _ := Collectors(context.Background(), store)
	if c := runs["candles"]; c.OK || len(c.Errors) != 2 || !strings.Contains(c.Errors[0], "ETH-USDT 1h: feed down") || c.Added != 2*window {
		t.Fatalf("%+v", c)
	}
	if _, ok := runs["news"]; ok {
		t.Fatal("disabled collector ran")
	}
}

func TestOneDaemonPerStore(t *testing.T) {
	store, _, cfg := setup(t)
	ctx := context.Background()
	other := datastore.Lease{Owner: "other", PID: 9, TTL: "3m"}
	if err := store.AcquireLease(ctx, LeaseName, other, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, cfg, true); !errors.Is(err, datastore.ErrLeaseHeld) {
		t.Fatal(err)
	}
	// After the other daemon stops renewing, this one takes over.
	cfg.Now = func() time.Time { return now.Add(5 * time.Minute) }
	if err := Run(ctx, cfg, true); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, Config{Store: store, Market: &market{calls: map[string]int{}}, Interval: time.Minute}, true); err == nil {
		t.Fatal("ran without an owner")
	}
}

func TestRunsUntilCancelled(t *testing.T) {
	store, m, cfg := setup(t)
	cfg.Interval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Run(ctx, cfg, false) }()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		m.mu.Lock()
		passes := m.calls["tickers"]
		m.mu.Unlock()
		if passes >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected several passes", passes)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if lease, _ := store.ReadLease(context.Background(), LeaseName); lease != nil {
		t.Fatal("lease kept after cancellation")
	}
}

func TestRequestsAreSpaced(t *testing.T) {
	s := &spacer{gap: 30 * time.Millisecond}
	began := time.Now()
	for range 4 {
		if err := s.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if elapsed := time.Since(began); elapsed < 90*time.Millisecond || s.count() != 4 {
		t.Fatal(elapsed, s.count())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.next = time.Now().Add(time.Hour)
	if err := s.wait(ctx); err == nil {
		t.Fatal("waited after cancellation")
	}
}

// A daemon whose lease was taken over stops instead of collecting beside
// the new holder.
func TestStopsWhenLeaseIsTaken(t *testing.T) {
	store, m, cfg := setup(t)
	cfg.Interval = 10 * time.Millisecond
	m.onTickers = func(n int) {
		if n == 1 {
			later := now.Add(10 * time.Minute)
			if err := store.AcquireLease(context.Background(), LeaseName, datastore.Lease{Owner: "new", PID: 2, TTL: "1h"}, later); err != nil {
				t.Error(err)
			}
		}
	}
	err := Run(context.Background(), cfg, false)
	if !errors.Is(err, datastore.ErrLeaseHeld) || m.calls["tickers"] != 1 {
		t.Fatal(err, m.calls)
	}
	if lease, _ := store.ReadLease(context.Background(), LeaseName); lease == nil || lease.Owner != "new" {
		t.Fatal("released the new holder's lease", lease)
	}
}

func TestDaemonKeepsIndicators(t *testing.T) {
	store, _, cfg := setup(t)
	ctx := context.Background()
	cfg.Indicators, cfg.Timeframes = true, []string{"1h", "1d_okx", "1m"}
	// Older candles than the daemon's window get their indicators too.
	old := bars.LastClose(now, "1h").Add(-900 * time.Hour)
	var list []okx.Candle
	for i := range 300 {
		list = append(list, okx.Candle{OpenMS: old.Add(time.Duration(i) * time.Hour).UnixMilli(), Open: "1", High: "2", Low: "0.5", Close: "1.5", Volume: "3", QuoteVolume: "4.5", Confirmed: true})
	}
	if _, _, err := store.PutCandles(ctx, "BTC-USDT", "1h", list, "test", now); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, cfg, true); err != nil {
		t.Fatal(err)
	}
	runs, err := Collectors(ctx, store)
	if err != nil || !runs["indicators"].OK || runs["indicators"].Added != (900-249)+3*(600-249) || runs["indicators"].Requests != 0 {
		t.Fatalf("%+v %v", runs["indicators"], err)
	}
	if c, _ := store.IndicatorTotals(ctx); c.Series != 4 {
		t.Fatalf("%+v", c)
	}
}

// When OKX does not answer, a pass gives up after three requests, watch
// included, and the next pass tries again.
func TestPassStopsAskingWhenOKXIsSilent(t *testing.T) {
	_, m, cfg := setup(t)
	silent := &silentMarket{market: m, down: true}
	cfg.Market = silent
	cfg.Timeframes = []string{"5m", "1h", "4h", "1d"}
	var watchErr error
	cfg.Watch = func(ctx context.Context, m Market, _ time.Time) Collector {
		_, watchErr = m.Tickers(ctx, "SPOT")
		return Collector{}
	}
	cfg.WatchInterval, cfg.Log = time.Minute, log.New(io.Discard, "", 0)
	r := &runner{Config: cfg, market: spaced{silent, &spacer{}, &breaker{}}, status: map[string]Collector{}, computed: map[string]bool{}, ttl: time.Hour,
		lease: datastore.Lease{Owner: cfg.Owner, TTL: time.Hour.String()}}
	r.pass(context.Background())
	if silent.asked != maxFailures || watchErr == nil || !strings.Contains(watchErr.Error(), "OKX does not answer") {
		t.Fatalf("%d requests, watch: %v", silent.asked, watchErr)
	}
	silent.down, r.status = false, map[string]Collector{}
	r.pass(context.Background())
	if c := r.status["candles"]; !c.OK || c.Added == 0 || watchErr != nil {
		t.Fatalf("%+v %v", c, watchErr)
	}
}

type silentMarket struct {
	*market
	down  bool
	asked int
}

func (s *silentMarket) HistoryCandles(ctx context.Context, inst, bar string, after int64, limit int) ([]okx.Candle, error) {
	if s.down {
		s.asked++
		return nil, &okx.TransportError{Path: "/candles", Reason: "timeout"}
	}
	return s.market.HistoryCandles(ctx, inst, bar, after, limit)
}

func (s *silentMarket) Tickers(ctx context.Context, instType string) ([]okx.Ticker, error) {
	if s.down {
		s.asked++
		return nil, &okx.TransportError{Path: "/tickers", Reason: "timeout"}
	}
	return s.market.Tickers(ctx, instType)
}
