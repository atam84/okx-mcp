package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/okx"
)

type candleMarket struct{ calls int }

func (c *candleMarket) HistoryCandles(_ context.Context, _, _ string, after int64, limit int) ([]okx.Candle, error) {
	c.calls++
	var out []okx.Candle
	for ms := after - 3600000; len(out) < limit; ms -= 3600000 {
		out = append(out, okx.Candle{OpenMS: ms, Open: "1", High: "2", Low: "0.5", Close: "1.5", Volume: "3", QuoteVolume: "4.5", Confirmed: true})
	}
	return out, nil
}

func (c *candleMarket) Instruments(context.Context, string) ([]okx.Instrument, error) {
	c.calls++
	return []okx.Instrument{{InstType: okx.InstSpot, InstID: "OP-USDT", BaseCcy: "OP", QuoteCcy: "USDT", State: "live", InstCategory: "1"}}, nil
}

func (c *candleMarket) Tickers(context.Context, string) ([]okx.Ticker, error) {
	c.calls++
	return []okx.Ticker{{InstID: "OP-USDT", Last: "0.27", VolCcy24h: "1000"}}, nil
}

// plugins run collects the data a plugin declares into the data store given
// on the command line, and plugins test runs its example the same way.
func TestPluginsRunWithMarketData(t *testing.T) {
	_, data := isolateStore(t)
	dir := t.TempDir()
	t.Setenv("OKX_PLUGINS_DIR", dir)
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	market := &candleMarket{}
	old := marketClient
	marketClient = func(bool) (marketdata.Exchange, error) { return market, nil }
	t.Cleanup(func() { marketClient = old })
	buildPlugin(t, dir, "count-candles")
	input := filepath.Join(t.TempDir(), "in.json")
	if err := os.WriteFile(input, []byte(`{"instruments":["OP-USDT"],"days":3}`), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out := cliOutput(t, "plugins", "run", "count-candles", "-input", input); code != 0 || !strings.Contains(out, `"candles":72`) || !strings.Contains(out, `"fetched":72`) {
		t.Fatal(code, out)
	}
	if _, err := os.Stat(filepath.Join(data, "live.db")); err != nil {
		t.Fatal("candles not stored", err)
	}
	// The example asks for BTC-USDT, unknown to this market.
	if code, out := cliOutput(t, "plugins", "test", "count-candles"); code != 0 || !strings.Contains(out, `"unavailable":1`) {
		t.Fatal(code, out)
	}
	// Offline from another data store finds nothing and calls nothing.
	calls := market.calls
	if err := os.WriteFile(input, []byte(`{"instruments":["OP-USDT"],"days":3,"offline":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out := cliOutput(t, "plugins", "run", "count-candles", "-input", input, "-data-dir", t.TempDir()); code != 0 || !strings.Contains(out, `"candles":0`) || market.calls != calls {
		t.Fatal(code, out)
	}
	if err := os.WriteFile(input, []byte(`{"top":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out := cliOutput(t, "plugins", "run", "count-candles", "-input", input); code == 0 || !strings.Contains(out, "market data: give instruments or a top count") {
		t.Fatal(code, out)
	}
}

// buildPlugin builds a repository plugin into the plugins directory dir and
// approves it.
func buildPlugin(t *testing.T, dir, id string) {
	t.Helper()
	pkg := filepath.Join(dir, id)
	if err := os.Mkdir(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(pkg, "plugin"), ".")
	build.Dir = "../../plugins/" + id
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	payload, err := os.ReadFile(filepath.Join(pkg, "plugin"))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile("../../plugins/" + id + "/manifest.template.json")
	if err != nil {
		t.Fatal(err)
	}
	r := strings.NewReplacer("__VERSION__", "1.0.0-beta", "__PLATFORM__", runtime.GOOS+"/"+runtime.GOARCH, "__EXECUTABLE__", "plugin", "__SHA256__", fmt.Sprintf("%x", sha256.Sum256(payload)))
	if err := os.WriteFile(filepath.Join(pkg, "manifest.json"), []byte(r.Replace(string(manifest))), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out := cliOutput(t, "plugins", "enable", id); code != 0 {
		t.Fatal(out)
	}
}

// range-scanner's manifest is accepted and its output matches its schema.
func TestRangeScannerThroughCore(t *testing.T) {
	isolateStore(t)
	dir := t.TempDir()
	t.Setenv("OKX_PLUGINS_DIR", dir)
	t.Setenv("OKX_CONFIG_DIR", t.TempDir())
	t.Setenv("OKX_NEWS_DB", filepath.Join(t.TempDir(), "news.db"))
	old := marketClient
	marketClient = func(bool) (marketdata.Exchange, error) { return &candleMarket{}, nil }
	t.Cleanup(func() { marketClient = old })
	buildPlugin(t, dir, "range-scanner")
	input := filepath.Join(t.TempDir(), "in.json")
	if err := os.WriteFile(input, []byte(`{"instruments":["OP-USDT","NOPE-USDT"],"days":30,"mode":"sell_first"}`), 0600); err != nil {
		t.Fatal(err)
	}
	code, out := cliOutput(t, "plugins", "run", "range-scanner", "-input", input)
	if code != 0 || !strings.Contains(out, `"reasons":["trending","invalid_book","low_volume"]`) || !strings.Contains(out, `"reason":"unknown_instrument"`) || !strings.Contains(out, `"news_checked":false`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "plugins", "test", "range-scanner"); code != 0 || !strings.Contains(out, `"evaluated":0`) {
		t.Fatal(code, out)
	}
}

func TestNewsUnlocksCommands(t *testing.T) {
	db := filepath.Join(t.TempDir(), "news.db")
	file := filepath.Join(t.TempDir(), "unlocks.csv")
	if err := os.WriteFile(file, []byte("asset,time,quantity,pct_circulating,category\nSTRK,2027-01-15,127000000,3.1,team\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if code, out := cliOutput(t, "news", "import-unlocks", "-file", file, "-news-db", db); code == 0 || !strings.Contains(out, "name the source") {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "news", "import-unlocks", "-file", file, "-source", "manual", "-news-db", db); code != 0 || !strings.Contains(out, `"imported":1`) {
		t.Fatal(code, out)
	}
	asOf := "1799798400000" // 2027-01-13
	if code, out := cliOutput(t, "news", "unlocks", "-asset", "strk", "-as-of-ms", asOf, "-days", "7", "-news-db", db); code != 0 || !strings.Contains(out, `"pct_circulating":"3.1"`) || !strings.Contains(out, `"checked":false`) {
		t.Fatal(code, out)
	}
	for _, bad := range [][]string{{"news", "unlocks", "-days", "181", "-news-db", db}, {"news", "import-unlocks", "-news-db", db}, {"news", "latest", "-file", file, "-news-db", db}} {
		if code, out := cliOutput(t, bad...); code == 0 {
			t.Errorf("accepted %v: %s", bad, out)
		}
	}
}
