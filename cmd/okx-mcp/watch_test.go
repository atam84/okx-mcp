package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/daemon"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/watch"
)

// steadyMarket returns flat candles of any timeframe and SOL far above
// them: a big rise in the last hour.
func steadyMarket() daemon.Market {
	steps := map[string]int64{"5m": 300000, "1H": 3600000, "1D": 86400000}
	return tickerMarket{pageFetcher(func(_, bar string, after int64, limit int) ([]okx.Candle, error) {
		var rows []okx.Candle
		for i := 1; i <= limit; i++ {
			rows = append(rows, testCandle(after-int64(i)*steps[bar]))
		}
		return rows, nil
	})}
}

func TestWatchCommands(t *testing.T) {
	isolateStore(t)
	t.Setenv("OKX_API_KEY", "never-loaded")
	t.Setenv("OKX_NEWS_DB", filepath.Join(t.TempDir(), "news.db"))
	publicFetcher = func(bool) (daemon.Market, error) { return steadyMarket(), nil }

	code, out := cliOutput(t, "watch", "add", "SOL-USDT", "-detectors", "big-move,order-touch", "-ttl", "7d", "-note", "stop F SOL-12", "-held", "-tags", "F-SOL-12")
	if code != 0 || !strings.Contains(out, `"detectors": [`) || !strings.Contains(out, `"held": true`) || !strings.Contains(out, `"F-SOL-12"`) {
		t.Fatal(code, out)
	}
	for _, bad := range [][]string{
		{"add", "SOL-USDT", "-detectors", "rsi"},
		{"add", "-detectors", "big-move"},
		{"add", "ETH-USDT", "-detectors", "nope"},
		{"add", "ETH-USDT", "-detectors", "big-move", "-ttl", "2y"},
		{"add", "ETH-USDT", "-detectors", "big-move", "-source", "scanner"},
		{"add", "ETH-USDT", "-detectors", "big-move", "-tags", "a,b,c,d,e,f"},
		{"ack"},
		{"ack", "0"},
		{"ack", "1", "-note", "a\tb"},
		{"changes", "-limit", "0"},
		{"add", "*", "-detectors", "big-move"},
		{"events", "-severity", "urgent"},
		{"wait", "-poll", "10ms"},
		{"serve", "-interval", "10s"},
		{"add-from-scan"},
		{"frobnicate"},
	} {
		if code, out := cliOutput(t, append([]string{"watch"}, bad...)...); code == 0 {
			t.Errorf("accepted %v: %s", bad, out)
		}
	}
	if code, out := cliOutput(t, "watch"); code != 0 || !strings.Contains(out, `"id": "SOL-USDT"`) || !strings.Contains(out, `"note": "stop F SOL-12"`) {
		t.Fatal(code, out)
	}
	// A held pair that rose: an action event, exit 3.
	code, out = cliOutput(t, "watch", "once")
	if code != 3 || !strings.Contains(out, `"kind": "big-move"`) || strings.Contains(out, "never-loaded") {
		t.Fatal(code, out)
	}
	r := decode[watch.Report](t, out)
	if r.Actions != 2 || len(r.Events) != 2 || r.Events[0].Severity != watch.Action {
		t.Fatalf("%+v", r)
	}
	// The same pass again: nothing new inside the cooldown.
	if code, out := cliOutput(t, "watch", "once"); code != 0 || !strings.Contains(out, `"events": []`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "events", "-severity", "action", "-limit", "1"); code != 0 || strings.Count(out, `"kind": "big-move"`) != 1 {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "wait", "-after", "0", "-poll", "1s", "-timeout", "5s"); code != 3 || !strings.Contains(out, `"severity": "action"`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "ack", "1,99", "-note", "looked"); code != 0 || !strings.Contains(out, `"acknowledged": [
    1
  ]`) || !strings.Contains(out, `"skipped": [
    99
  ]`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "events", "-unacked"); code != 0 || strings.Contains(out, `"id": 1,`) || !strings.Contains(out, `"id": 2,`) {
		t.Fatal(code, out)
	}
	began := time.Now()
	if code, out := cliOutput(t, "watch", "wait", "-poll", "1s", "-timeout", "1s"); code != 0 || out != "" || time.Since(began) > 10*time.Second {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "pause", "SOL-USDT"); code != 0 {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "once"); code != 0 || !strings.Contains(out, `"active": 0`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "resume", "SOL-USDT"); code != 0 {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "remove", "SOL-USDT"); code != 0 {
		t.Fatal(code, out)
	}
	if code, _ := cliOutput(t, "watch", "remove", "SOL-USDT"); code != 1 {
		t.Fatal("removing a missing entry must fail")
	}

	// Scanner entries: a user entry is kept, a pair rejected twice is removed.
	if code, out := cliOutput(t, "watch", "add", "ETH-USDT", "-detectors", "big-move"); code != 0 {
		t.Fatal(code, out)
	}
	scan := filepath.Join(t.TempDir(), "scan.json")
	write := func(arbPassed string) {
		if err := os.WriteFile(scan, []byte(`{"steps":[0.03,0.02],"results":[
{"instrument":"ARB-USDT","passed":`+arbPassed+`,"score":2},{"instrument":"ETH-USDT","passed":true,"score":1},{"instrument":"OP-USDT","passed":true,"score":0.5}]}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("true")
	if code, out := cliOutput(t, "watch", "add-from-scan", "-file", scan, "-top", "2"); code != 0 || !strings.Contains(out, `"added": [
    "ARB-USDT"
  ]`) || !strings.Contains(out, `"kept_user_entries"`) {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "watch", "list")
	if code != 0 || !strings.Contains(out, `"range-swing:2:1:48"`) || !strings.Contains(out, `"source": "scanner"`) || strings.Contains(out, "OP-USDT") {
		t.Fatal(code, out)
	}
	write("false")
	if code, out := cliOutput(t, "watch", "add-from-scan", "-file", scan); code != 0 || !strings.Contains(out, `"rejected_once"`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "add-from-scan", "-file", scan); code != 0 || !strings.Contains(out, `"removed": [
    "ARB-USDT"
  ]`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "list"); code != 0 || strings.Contains(out, "ARB-USDT") || !strings.Contains(out, "ETH-USDT") || !strings.Contains(out, "OP-USDT") {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "watch", "changes", "-limit", "3")
	if code != 0 || strings.Count(out, `"origin": "scanner"`) != 3 || !strings.Contains(out, `"action": "remove"`) {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "watch", "changes")
	for _, want := range []string{`"origin": "cli"`, `"action": "ack"`, `"action": "pause"`, `"action": "resume"`, `"action": "add"`} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatal(want, code, out)
		}
	}
}

// watch wait ends by itself on a dead watch instead of waiting for an event
// that nothing can record; list and events warn.
func TestWatchWaitOnADeadWatch(t *testing.T) {
	isolateStore(t)
	publicFetcher = func(bool) (daemon.Market, error) { return steadyMarket(), nil }
	if code, out := cliOutput(t, "watch", "add", "SOL-USDT", "-detectors", "volume-spike"); code != 0 {
		t.Fatal(out)
	}
	if code, out := cliOutput(t, "watch", "once"); code != 0 {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "wait", "-poll", "1s", "-timeout", "3s", "-blind-after", "1s"); code != 0 || out != "" {
		t.Fatal("a fresh pass is not blind", code, out)
	}
	old := dataNow
	dataNow = func() time.Time { return old().Add(40 * time.Minute) }
	if code, out := cliOutput(t, "watch", "wait", "-poll", "1s", "-timeout", "20s", "-blind-after", "1s"); code != 4 || !strings.Contains(out, "the watch is blind: no pass for 40 min") {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "watch", "wait", "-poll", "1s", "-timeout", "2s", "-blind-after", "0"); code != 0 || out != "" {
		t.Fatal("0 turns it off", code, out)
	}
	for _, action := range []string{"list", "events"} {
		if code, out := cliOutput(t, "watch", action); code != 0 || !strings.Contains(out, "warning: the watch is blind") {
			t.Fatal(action, code, out)
		}
	}
}
