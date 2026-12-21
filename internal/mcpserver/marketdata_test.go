package mcpserver

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/pluginmanager"
)

// A plugin that declares data_requests gets candles from the server's own
// store and client, and the core's refusals reach the caller.
func TestRunPluginWithMarketData(t *testing.T) {
	isolateData(t)
	m := pluginmanager.Manager{Dir: t.TempDir(), Core: "1.1.0-beta", Policy: filepath.Join(t.TempDir(), "plugins.json")}
	pkg := filepath.Join(m.Dir, "count-candles")
	if err := os.Mkdir(pkg, 0700); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-o", filepath.Join(pkg, "plugin"), ".")
	build.Dir = "../../plugins/count-candles"
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	payload, err := os.ReadFile(filepath.Join(pkg, "plugin"))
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
	ex := newFake()
	ex.candles = func(inst, bar string, after int64, limit int) ([]okx.Candle, error) {
		var out []okx.Candle
		for ms := after - 3600000; len(out) < limit; ms -= 3600000 {
			out = append(out, okx.Candle{OpenMS: ms, Open: "1", High: "2", Low: "0.5", Close: "1.5", Volume: "3", QuoteVolume: "4.5", Confirmed: true})
		}
		return out, nil
	}
	cs := connect(t, ex, Options{Plugins: m, Version: m.Core})
	got, msg := call[pluginResult](t, cs, "run_plugin", map[string]any{"id": "count-candles", "data": map[string]any{"instruments": []string{"BTC-USDT", "NOPE-USDT"}, "days": 2}})
	if msg != "" || got.Result["candles"] != float64(48) || got.Result["instruments"] != float64(1) || got.Result["unavailable"] != float64(1) {
		t.Fatal(got, msg)
	}
	if _, msg := call[pluginResult](t, cs, "run_plugin", map[string]any{"id": "count-candles", "data": map[string]any{"top": 0}}); !strings.Contains(msg, "market data: give instruments or a top count") {
		t.Fatal(msg)
	}
	// Offline, the second run reads the stored candles only.
	calls := ex.calls["HistoryCandles 1H"]
	got, msg = call[pluginResult](t, cs, "run_plugin", map[string]any{"id": "count-candles", "data": map[string]any{"instruments": []string{"BTC-USDT"}, "days": 2, "offline": true}})
	if msg != "" || got.Result["candles"] != float64(48) || ex.calls["HistoryCandles 1H"] != calls {
		t.Fatal(got, msg)
	}
}
