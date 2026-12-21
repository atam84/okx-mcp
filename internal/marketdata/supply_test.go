package marketdata

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	plugin "github.com/atam84/okx-mcp/sdk/go"
	model "github.com/atam84/okx-mcp/sdk/go/news"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/news"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/pluginmanager"
)

var testNow = time.Date(2026, 12, 21, 17, 0, 8, 0, time.UTC)

// fakeOKX serves a deterministic hourly series for every listed instrument.
type fakeOKX struct {
	mu      sync.Mutex
	calls   int
	limited int
}

func price(inst string, ms int64) float64 {
	h := ms / 3600000
	return float64(len(inst)) + float64(h%24)/10
}

func candle(inst string, ms int64) okx.Candle {
	p := price(inst, ms)
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return okx.Candle{OpenMS: ms, Open: f(p), High: f(p + 0.5), Low: f(p - 0.5), Close: f(p + 0.1), Volume: "10", QuoteVolume: f(10 * p), Confirmed: true}
}

func (f *fakeOKX) HistoryCandles(_ context.Context, inst, bar string, after int64, limit int) ([]okx.Candle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.limited > 0 {
		f.limited--
		return nil, &okx.RateLimitError{Until: time.Now().Add(10 * time.Millisecond)}
	}
	if bar != "1H" || inst == "BROKEN-USDT" {
		return nil, fmt.Errorf("unexpected request")
	}
	var out []okx.Candle
	for ms := after - 3600000; len(out) < limit && ms > after-3600000*int64(limit)-1; ms -= 3600000 {
		out = append(out, candle(inst, ms))
	}
	return out, nil
}

func (f *fakeOKX) Instruments(context.Context, string) ([]okx.Instrument, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	row := func(base, cat, state string) okx.Instrument {
		return okx.Instrument{InstType: okx.InstSpot, InstID: base + "-USDT", BaseCcy: base, QuoteCcy: "USDT", State: state, InstCategory: cat}
	}
	return []okx.Instrument{row("BTC", "1", "live"), row("USDC", "1", "live"), row("XNVDA", "3", "live"), row("PAXG", "4", "live"),
		row("OP", "1", "live"), row("OLD", "1", "suspend"), row("BROKEN", "1", "live"), {InstID: "BTC-EUR", BaseCcy: "BTC", QuoteCcy: "EUR", State: "live"}}, nil
}

func (f *fakeOKX) Tickers(context.Context, string) ([]okx.Ticker, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	t := func(id, vol string) okx.Ticker {
		return okx.Ticker{InstID: id, Last: "2", BidPx: "1.99", BidSz: "100", AskPx: "2.01", AskSz: "50", VolCcy24h: okx.Text(vol), Ts: okx.Text(strconv.FormatInt(testNow.UnixMilli(), 10))}
	}
	return []okx.Ticker{t("BTC-USDT", "900"), t("USDC-USDT", "1000"), t("XNVDA-USDT", "500"), t("PAXG-USDT", "400"), t("OP-USDT", "300"), t("OLD-USDT", "9999"), t("BROKEN-USDT", "1"), t("BTC-EUR", "5000")}, nil
}

func supplier(t *testing.T, ex *fakeOKX) (Supplier, *datastore.Store) {
	t.Helper()
	store, err := datastore.Open(t.Context(), t.TempDir(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return Supplier{Exchange: ex, Store: func(context.Context) (*datastore.Store, error) { return store, nil }, Now: func() time.Time { return testNow }, PageGap: time.Millisecond}, store
}

var request = pluginmanager.DataRequests{
	Universe: pluginmanager.Universe{DefaultTop: 3, Max: 10, SkipAssets: []string{"USDC"}},
	Candles:  &pluginmanager.CandleRequest{Timeframes: []string{"1h"}, DefaultDays: 2, MaxDays: 30},
	Tickers:  true,
	News:     &pluginmanager.Window{Days: 7},
}

func supply(t *testing.T, s Supplier, d pluginmanager.DataRequests, in string) (plugin.Market, error) {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(in), &obj); err != nil {
		t.Fatal(err)
	}
	raw, err := s.Supply(t.Context(), "probe", d, obj)
	if err != nil {
		return plugin.Market{}, err
	}
	var m plugin.Market
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func TestSupplyRanksFetchesAndStores(t *testing.T) {
	ex := &fakeOKX{limited: 1}
	s, store := supplier(t, ex)
	m, err := supply(t, s, request, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, row := range m.Instruments {
		ids = append(ids, row.Instrument)
	}
	// USDC skipped, the suspended pair and the EUR pair never ranked.
	if !slices.Equal(ids, []string{"BTC-USDT", "XNVDA-USDT", "PAXG-USDT"}) || m.Days != 2 || !m.AsOf.Equal(testNow) || m.Offline {
		t.Fatal(ids, m.Days, m.AsOf)
	}
	btc, stock, gold := m.Instruments[0], m.Instruments[1], m.Instruments[2]
	if btc.Category != "crypto" || stock.Category != "stocks" || gold.Category != "commodities" || btc.State != "live" {
		t.Fatal(btc.Category, stock.Category, gold.Category)
	}
	if tk := btc.Ticker; tk == nil || tk.Bid != 1.99 || tk.AskSize != 50 || tk.Volume24hUSDT != 900 || !tk.Time.Equal(testNow.Truncate(time.Millisecond)) {
		t.Fatalf("%+v", btc.Ticker)
	}
	series := btc.Candles["1h"]
	end := time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC)
	if len(series.Bars) != 48 || series.Missing != 0 || series.Fetched != 48 || !series.End.Equal(end) || !series.Start.Equal(end.Add(-48*time.Hour)) {
		t.Fatalf("%d bars, %d missing, %d fetched, %s..%s", len(series.Bars), series.Missing, series.Fetched, series.Start, series.End)
	}
	first, last := series.Bars[0], series.Bars[47]
	if first.OpenMS != end.Add(-48*time.Hour).UnixMilli() || last.OpenMS != end.Add(-time.Hour).UnixMilli() || last.Close != price("BTC-USDT", last.OpenMS)+0.1 {
		t.Fatalf("%+v %+v", first, last)
	}
	// The news database was not offered, so news were not checked.
	if m.NewsChecked || m.UnlocksChecked {
		t.Fatal("news or unlocks claimed")
	}
	// A second call reads candles from the store only: two calls for the
	// instruments and tickers, none for candles.
	calls := ex.calls
	again, err := supply(t, s, request, `{"instruments":["btc-usdt"],"top":0}`)
	if err != nil || ex.calls != calls+2 || again.Instruments[0].Candles["1h"].Fetched != 0 || len(again.Instruments[0].Candles["1h"].Bars) != 48 {
		t.Fatal(err, ex.calls-calls)
	}
	stored, err := store.Candles(t.Context(), "BTC-USDT", "1h", 0, end.UnixMilli())
	if err != nil || len(stored) != 48 {
		t.Fatal(len(stored), err)
	}
}

func TestSupplyOfflineAndAsOf(t *testing.T) {
	ex := &fakeOKX{}
	s, _ := supplier(t, ex)
	if _, err := supply(t, s, request, `{"instruments":["OP-USDT"],"days":3,"as_of":"2026-12-20T12:30:00Z"}`); err != nil {
		t.Fatal(err)
	}
	calls := ex.calls
	m, err := supply(t, s, request, `{"instruments":["OP-USDT","NEW-USDT"],"days":1,"as_of":"2026-12-20T12:30:00Z","offline":true}`)
	if err != nil || ex.calls != calls || !m.Offline || len(m.Instruments) != 2 || m.Instruments[0].Category != "" || m.Instruments[0].Ticker != nil {
		t.Fatal(err, ex.calls-calls)
	}
	op, fresh := m.Instruments[0].Candles["1h"], m.Instruments[1].Candles["1h"]
	if len(op.Bars) != 24 || op.Missing != 0 || !op.End.Equal(time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)) || len(fresh.Bars) != 0 || fresh.Missing != 24 {
		t.Fatal(len(op.Bars), op.Missing, op.End, fresh.Missing)
	}
	// Online, a past as_of says the tickers are current; unknown pairs are
	// reported, and a failing series is kept with a note.
	m, err = supply(t, s, request, `{"instruments":["OP-USDT","NOPE-USDT","BROKEN-USDT"],"as_of":"2026-12-20T12:30:00Z"}`)
	if err != nil || len(m.Unavailable) != 1 || m.Unavailable[0] != (plugin.Unavailable{Instrument: "NOPE-USDT", Reason: "unknown_instrument"}) || len(m.Instruments) != 2 {
		t.Fatalf("%v %+v", err, m.Unavailable)
	}
	notes := strings.Join(m.Notes, "\n")
	if !strings.Contains(notes, "are current, not as of as_of") || !strings.Contains(notes, "BROKEN-USDT 1h: fetch from OKX failed") || m.Instruments[1].Candles["1h"].Missing != 48 {
		t.Fatal(notes)
	}
}

func TestSupplyRefusesBadRequests(t *testing.T) {
	s, _ := supplier(t, &fakeOKX{})
	for in, want := range map[string]string{
		`{"instruments":"BTC-USDT"}`:                         "list of Spot USDT pairs",
		`{"instruments":["BTC-EUR"]}`:                        "Spot USDT pairs",
		`{"instruments":["USDT-USDT"]}`:                      "Spot USDT pairs",
		`{"top":11}`:                                         "top must be",
		`{"top":1.5}`:                                        "top must be",
		`{"top":0}`:                                          "give instruments or a top count",
		`{"instruments":["A-USDT","B-USDT"],"top":9}`:        "exceed 10",
		`{"days":31}`:                                        "days must be",
		`{"as_of":"2027-01-01T00:00:00Z"}`:                   "as_of",
		`{"as_of":"yesterday"}`:                              "as_of",
		`{"offline":"yes"}`:                                  "offline must be",
		`{"offline":true}`:                                   "offline needs explicit instruments",
		`{"instruments":["OP-USDT"],"top":1,"offline":true}`: "offline needs explicit instruments",
	} {
		if _, err := supply(t, s, request, in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", in, err)
		}
	}
}

func TestSupplyNewsReadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "news.db")
	db, err := news.Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	at := func(d time.Duration) int64 { return testNow.Add(d).UnixMilli() }
	articles := []model.Article{
		{Source: "okx", URL: "https://www.okx.com/a1", Title: "OKX to delist OP spot pairs", PublishedMS: at(-48 * time.Hour), ReceivedMS: at(-48 * time.Hour), AvailableMS: at(-48 * time.Hour)},
		{Source: "rss", URL: "https://example.com/b", Title: "BTC " + strings.Repeat("x", 300), PublishedMS: at(-time.Hour), ReceivedMS: at(-time.Hour), AvailableMS: at(-time.Hour)},
		{Source: "rss", URL: "https://example.com/c", Title: "OP exploit drains a bridge", PublishedMS: at(-10 * 24 * time.Hour), ReceivedMS: at(-10 * 24 * time.Hour), AvailableMS: at(-10 * 24 * time.Hour)},
		{Source: "rss", URL: "https://example.com/d", Title: "OP hacked, later news", PublishedMS: at(time.Hour), ReceivedMS: at(time.Hour), AvailableMS: at(time.Hour)},
	}
	if _, err := db.Save(t.Context(), articles); err != nil {
		t.Fatal(err)
	}
	db.Close()
	before, _ := os.ReadFile(path)
	s, _ := supplier(t, &fakeOKX{})
	s.News = func() (*news.Store, error) { return news.Open(path, false) }
	d := request
	d.Candles = nil
	m, err := supply(t, s, d, `{"instruments":["OP-USDT","BTC-USDT"]}`)
	if err != nil || !m.NewsChecked {
		t.Fatal(err)
	}
	op, btc := m.Instruments[0].News, m.Instruments[1].News
	if len(op) != 1 || op[0].Category != "DELISTING" || op[0].Source != "okx" || !op[0].Published.Equal(testNow.Add(-48*time.Hour).Truncate(time.Millisecond)) {
		t.Fatalf("%+v", op)
	}
	if len(btc) != 1 || len([]rune(btc[0].Title)) != 200 {
		t.Fatalf("%+v", btc)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatal("news database changed")
	}
	s.News = func() (*news.Store, error) { return news.Open(filepath.Join(t.TempDir(), "none.db"), false) }
	if m, err = supply(t, s, d, `{"instruments":["OP-USDT"]}`); err != nil || m.NewsChecked || !strings.Contains(strings.Join(m.Notes, " "), "news not checked") {
		t.Fatal(err, m.Notes)
	}
}

// PL-01 acceptance: an example plugin receives 50 x 1440 hourly candles from
// a warm store in under 5 seconds, inside the plugin memory limit.
func TestCountCandlesFromWarmStore(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a plugin")
	}
	s, store := supplier(t, &fakeOKX{})
	end := time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC).UnixMilli()
	var ids []string
	for i := range 50 {
		id := fmt.Sprintf("C%02d-USDT", i)
		ids = append(ids, id)
		list := make([]okx.Candle, 0, 1440)
		for ms := end - 1440*3600000; ms < end; ms += 3600000 {
			list = append(list, candle(id, ms))
		}
		if _, _, err := store.PutCandles(t.Context(), id, "1h", list, "okx", testNow); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	m := pluginmanager.Manager{Dir: dir, Core: "1.1.0-beta", Policy: filepath.Join(t.TempDir(), "plugins.json"), Data: s}
	pkg := filepath.Join(dir, "count-candles")
	if err := os.Mkdir(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(pkg, "plugin")
	build := exec.Command("go", "build", "-o", exe, ".")
	build.Dir = "../../plugins/count-candles"
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	payload, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile("../../plugins/count-candles/manifest.template.json")
	if err != nil {
		t.Fatal(err)
	}
	r := strings.NewReplacer("__VERSION__", "1.0.0-beta", "__PLATFORM__", runtime.GOOS+"/"+runtime.GOARCH, "__EXECUTABLE__", "plugin", "__SHA256__", fmt.Sprintf("%x", sha256.Sum256(payload)))
	if err := os.WriteFile(filepath.Join(pkg, "manifest.json"), []byte(r.Replace(string(manifest))), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEnabled("count-candles", true); err != nil {
		t.Fatal(err)
	}
	in, _ := json.Marshal(map[string]any{"instruments": ids, "days": 60, "offline": true})
	started := time.Now()
	out, err := m.Run(t.Context(), "count-candles", in)
	took := time.Since(started)
	var got struct {
		Instruments, Candles int
		Series               []struct{ Missing int }
	}
	if err != nil || json.Unmarshal(out, &got) != nil || got.Instruments != 50 || got.Candles != 50*1440 || got.Series[0].Missing != 0 {
		t.Fatal(string(out), err)
	}
	if took > 5*time.Second {
		t.Fatalf("took %s", took)
	}
	t.Logf("50 x 1440 candles supplied and counted in %s", took)
	// Without a supplier, the plugin cannot run.
	m.Data = nil
	if _, err := m.Run(t.Context(), "count-candles", in); err == nil || !strings.Contains(err.Error(), "market data") {
		t.Fatal(err)
	}

}

func TestSupplyUnlocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "news.db")
	db, err := news.Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	f, err := news.ParseUnlocks(strings.NewReader(`{"source":"manual","covers_from":"2026-12-01","covers_until":"2027-01-31","unlocks":[
 {"asset":"STRK","time":"2027-01-02","quantity":127000000,"pct_circulating":3.1},{"asset":"OP","time":"2027-01-20","quantity":31340000}]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ImportUnlocks(t.Context(), f, testNow); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, _ := supplier(t, &fakeOKX{})
	s.Unlocks = NewsUnlocks(func() (*news.Store, error) { return news.Open(path, false) })
	d := pluginmanager.DataRequests{Universe: pluginmanager.Universe{DefaultTop: 1, Max: 5}, Unlocks: &pluginmanager.Window{Days: 14}}
	m, err := supply(t, s, d, `{"instruments":["STRK-USDT","OP-USDT"],"offline":true}`)
	if err != nil || !m.UnlocksChecked {
		t.Fatal(err, m.Notes)
	}
	strk, op := m.Instruments[0].Unlocks, m.Instruments[1].Unlocks
	if len(strk) != 1 || *strk[0].PctCirculating != 3.1 || *strk[0].Quantity != 127000000 || strk[0].Source != "manual" || len(op) != 0 {
		t.Fatalf("%+v %+v", strk, op)
	}
	// Past the end of the imported period, nothing is claimed.
	m, err = supply(t, s, d, `{"instruments":["OP-USDT"],"offline":true,"as_of":"2026-12-21T17:00:00Z"}`)
	if err != nil || !m.UnlocksChecked {
		t.Fatal(err)
	}
	d.Unlocks.Days = 60
	if m, err = supply(t, s, d, `{"instruments":["OP-USDT"],"offline":true}`); err != nil || m.UnlocksChecked || !strings.Contains(strings.Join(m.Notes, " "), "unlocks not checked") || len(m.Instruments[0].Unlocks) != 1 {
		t.Fatal(err, m.Notes)
	}
}
