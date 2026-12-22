package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/daemon"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

type tickerMarket struct{ pageFetcher }

func (tickerMarket) Tickers(context.Context, string) ([]okx.Ticker, error) {
	return []okx.Ticker{{InstID: "SOL-USDT", Last: "125.4", Ts: okx.Text(fmt.Sprint(dataTestNow.UnixMilli()))}}, nil
}

func TestDaemonOnceAndStatus(t *testing.T) {
	isolateStore(t)
	t.Setenv("OKX_API_KEY", "never-loaded")
	publicFetcher = func(bool) (daemon.Market, error) {
		return tickerMarket{pageFetcher(func(_, _ string, after int64, limit int) ([]okx.Candle, error) {
			var rows []okx.Candle
			for i := 1; i <= limit; i++ {
				rows = append(rows, testCandle(after-int64(i)*3600000))
			}
			return rows, nil
		})}, nil
	}
	for _, bad := range [][]string{{"-interval", "5s", "-instruments", "SOL-USDT"}, {"-news-interval", "0", "-watch-interval", "0"}, {"-instruments", "SOL-USDT", "-watch-interval", "30s"}, {"-instruments", "SOL-USDT", "-news-source", "rumors"},
		{"-instruments", "SOL-USDT-SWAP"}, {"-instruments", "SOL-USDT", "-retention", "1w=1d"}, {"stop"}, {"-instruments", "SOL-USDT", "-news-interval", "10s"}} {
		if code, out := cliOutput(t, append([]string{"daemon"}, bad...)...); code == 0 {
			t.Errorf("accepted %v: %s", bad, out)
		}
	}
	if code, out := cliOutput(t, "daemon", "run", "-once", "-instruments", "sol-usdt", "-timeframes", "1h", "-news-interval", "0"); code != 0 || strings.Contains(out, "never-loaded") {
		t.Fatal(code, out)
	}
	code, out := cliOutput(t, "daemon", "status")
	state := decode[daemonState](t, out)
	if code != 0 || state.Running || state.Lease != nil || state.Collectors["candles"].Added != 600 || state.Collectors["tickers"].Added != 1 {
		t.Fatal(code, out)
	}
	if stats := decode[dataStats](t, func() string { _, o := cliOutput(t, "data", "stats"); return o }()); stats.Daemon == nil || stats.Tickers.Snapshots != 1 {
		t.Fatal(stats)
	}
	// A second daemon on the same store refuses to start.
	store, err := datastore.Open(context.Background(), "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AcquireLease(context.Background(), daemon.LeaseName, datastore.Lease{Owner: "other", PID: 1, TTL: "3m"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	store.Close()
	dataNow = time.Now
	if code, out := cliOutput(t, "daemon", "-once", "-instruments", "SOL-USDT", "-timeframes", "1h", "-news-interval", "0"); code != 1 || !strings.Contains(out, "another okx-mcp daemon") {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "daemon", "status"); code != 0 || !strings.Contains(out, `"running": true`) {
		t.Fatal(code, out)
	}
}

// The daemon and the data commands read public endpoints only: their
// client never carries a key, even when one is configured.
func TestPublicMarketHasNoKey(t *testing.T) {
	t.Setenv("OKX_API_KEY", "k")
	t.Setenv("OKX_API_SECRET", "s")
	t.Setenv("OKX_API_PASSPHRASE", "p")
	for _, demo := range []bool{false, true} {
		m, err := publicFetcher(demo)
		client, ok := m.(*okx.Client)
		if err != nil || !ok || client.HasCredentials() || client.Demo() != demo {
			t.Fatal(demo, err)
		}
	}
}
