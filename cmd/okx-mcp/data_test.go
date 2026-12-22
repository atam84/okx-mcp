package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/daemon"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

var dataTestNow = time.Date(2026, 12, 21, 12, 30, 0, 0, time.UTC)

func testCandle(ms int64) okx.Candle {
	return okx.Candle{OpenMS: ms, Open: "10", High: "11", Low: "9", Close: "10.5", Volume: "2", QuoteVolume: "21", Confirmed: true}
}

type pageFetcher func(inst, bar string, after int64, limit int) ([]okx.Candle, error)

func (f pageFetcher) HistoryCandles(_ context.Context, inst, bar string, after int64, limit int) ([]okx.Candle, error) {
	return f(inst, bar, after, limit)
}

func (f pageFetcher) Tickers(context.Context, string) ([]okx.Ticker, error) {
	return nil, errors.New("no tickers in this test")
}

// isolateStore points the data commands at temporary directories and a
// fixed clock, with no network.
func isolateStore(t *testing.T) (cache, data string) {
	t.Helper()
	cache, data = t.TempDir(), t.TempDir()
	t.Setenv("OKX_CANDLES_DIR", cache)
	t.Setenv(datastore.Env, data)
	t.Setenv(envFile, "")
	t.Setenv(envDemo, "")
	oldNow, oldFetch := dataNow, publicFetcher
	dataNow = func() time.Time { return dataTestNow }
	publicFetcher = func(bool) (daemon.Market, error) { return nil, errors.New("network disabled in tests") }
	t.Cleanup(func() { dataNow, publicFetcher = oldNow, oldFetch })
	return cache, data
}

func decode[T any](t *testing.T, raw string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return v
}

func TestDataImportVerifyBackfill(t *testing.T) {
	cache, _ := isolateStore(t)
	if code, out := cliOutput(t, "data", "stats"); code != 1 || !strings.Contains(out, "no live data store") {
		t.Fatal(code, out)
	}
	// Two days of legacy hourly files, one damaged file.
	day := dataTestNow.Truncate(24 * time.Hour)
	dir := filepath.Join(cache, "live", "BTC-USDT", "1h")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := 0
	for d := 2; d >= 1; d-- {
		var rows []okx.Candle
		start := day.Add(-time.Duration(d) * 24 * time.Hour)
		for h := range 24 {
			rows = append(rows, testCandle(start.Add(time.Duration(h)*time.Hour).UnixMilli()))
		}
		legacy += len(rows)
		raw, _ := json.Marshal(rows)
		if err := os.WriteFile(filepath.Join(dir, start.Format(time.DateOnly)+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, day.Format(time.DateOnly)+".json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out := cliOutput(t, "data", "import")
	report := decode[struct {
		Series         []datastore.Import
		Candles, Added int
	}](t, out)
	if code != 0 || report.Candles != legacy || report.Added != legacy || len(report.Series) != 1 || len(report.Series[0].Skipped) != 1 {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "data", "stats")
	stats := decode[dataStats](t, out)
	if code != 0 || len(stats.Series) != 1 || stats.Series[0].Candles != int64(legacy) || stats.Environment != "live" || stats.Schema != datastore.Version() {
		t.Fatal(code, out)
	}
	// No confirmed candle of the valid files is lost.
	store, err := datastore.Open(context.Background(), "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	got, err := store.Candles(context.Background(), "BTC-USDT", "1h", 0, day.UnixMilli())
	if err != nil || len(got) != legacy {
		t.Fatal(len(got), err)
	}
	// A deliberate hole of three hours in ETH-USDT.
	end := bars.LastClose(dataTestNow, "1h")
	var eth []okx.Candle
	for at := end.Add(-48 * time.Hour); at.Before(end); at = at.Add(time.Hour) {
		if gap := end.Sub(at); gap < 10*time.Hour || gap > 12*time.Hour {
			eth = append(eth, testCandle(at.UnixMilli()))
		}
	}
	if _, _, err := store.PutCandles(context.Background(), "ETH-USDT", "1h", eth, "test", dataTestNow); err != nil {
		t.Fatal(err)
	}
	code, out = cliOutput(t, "data", "verify")
	if code != 1 || !strings.Contains(out, `"slots": 3`) || !strings.Contains(out, "needs attention") || !strings.Contains(out, day.Format(time.DateOnly)+".json") {
		t.Fatal(code, out)
	}
	var asked []string
	publicFetcher = func(bool) (daemon.Market, error) {
		return pageFetcher(func(inst, bar string, after int64, limit int) ([]okx.Candle, error) {
			asked = append(asked, fmt.Sprintf("%s %s %d", inst, bar, limit))
			var rows []okx.Candle
			for i := 1; i <= limit; i++ {
				rows = append(rows, testCandle(after-int64(i)*3600000))
			}
			return rows, nil
		}), nil
	}
	code, out = cliOutput(t, "data", "backfill", "-instrument", "eth-usdt", "-timeframe", "1h", "-days", "2")
	filled := decode[[]backfillResult](t, strings.TrimSpace(out))
	if code != 0 || len(filled) != 1 || filled[0].Fetched != 3 || filled[0].Missing != 0 || len(asked) != 1 || asked[0] != "ETH-USDT 1H 3" {
		t.Fatal(code, out, asked)
	}
	code, out = cliOutput(t, "data", "verify")
	if code != 0 || !strings.Contains(out, `"ok": true`) {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "data", "backfill", "-instrument", "ETH-USDT", "-timeframe", "2h"); code != 1 {
		t.Fatal(code, out)
	}
}

func TestDataExportPruneVacuum(t *testing.T) {
	_, data := isolateStore(t)
	store, err := datastore.Open(context.Background(), "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	end := bars.LastClose(dataTestNow, "1h")
	var list []okx.Candle
	for at := end.Add(-72 * time.Hour); at.Before(end); at = at.Add(time.Hour) {
		list = append(list, testCandle(at.UnixMilli()))
	}
	if _, _, err := store.PutCandles(context.Background(), "SOL-USDT", "1h", list, "test", dataTestNow); err != nil {
		t.Fatal(err)
	}
	store.Close()
	out := filepath.Join(t.TempDir(), "sol.csv")
	since := end.Add(-24 * time.Hour).Format(time.RFC3339)
	if code, msg := cliOutput(t, "data", "export", "-instrument", "SOL-USDT", "-timeframe", "1h", "-format", "csv", "-since", since, "-out", out); code != 0 {
		t.Fatal(code, msg)
	}
	raw, err := os.ReadFile(out)
	st, _ := os.Stat(out)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if err != nil || st.Mode().Perm() != 0600 || len(lines) != 25 || lines[0] != "open_time,close_time,open,high,low,close,volume,volume_usdt" || !strings.HasPrefix(lines[1], since+",") {
		t.Fatal(err, lines[:2])
	}
	if code, msg := cliOutput(t, "data", "export", "-instrument", "SOL-USDT", "-timeframe", "1h", "-format", "csv", "-out", out); code != 1 || !strings.Contains(msg, "exists") {
		t.Fatal("export overwrote a file", code, msg)
	}
	code, msg := cliOutput(t, "data", "export", "-instrument", "SOL-USDT", "-timeframe", "1h", "-until", end.Add(-71*time.Hour).Format(time.RFC3339))
	if code != 0 || strings.Count(msg, "\n") != 1 || !strings.Contains(msg, `"instrument":"SOL-USDT"`) {
		t.Fatal(code, msg)
	}
	code, msg = cliOutput(t, "data", "prune", "-retention", "1h=2d,tickers=7d")
	pruned := decode[struct{ Deleted map[string]int64 }](t, msg)
	if code != 0 || pruned.Deleted["1h"] != 25 {
		t.Fatal(code, msg)
	}
	for _, bad := range [][]string{{"prune", "-retention", "1w=2d"}, {"prune", "-retention", "1h=2"}, {"export", "-instrument", "SOL-USDT,ETH-USDT"}, {"export", "-instrument", "SOL-USDT", "-format", "xml"}, {"frobnicate"}, {"verify", "-limit", "0"}, {"import", "-legacy-dir", "relative"}} {
		if code, msg := cliOutput(t, append([]string{"data"}, bad...)...); code == 0 {
			t.Errorf("accepted %v: %s", bad, msg)
		}
	}
	if code, msg := cliOutput(t, "data", "vacuum"); code != 0 || !strings.Contains(msg, "size_after_bytes") {
		t.Fatal(code, msg)
	}
	// The demo store is separate and absent.
	if code, msg := cliOutput(t, "data", "stats", "-demo"); code != 1 || !strings.Contains(msg, filepath.Join(data, "demo.db")) {
		t.Fatal(code, msg)
	}
}
