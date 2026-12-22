package datastore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

var ctx = context.Background()

var now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

const minute = int64(60000)

func candle(ms int64) okx.Candle {
	return okx.Candle{OpenMS: ms, Open: "10", High: "11", Low: "9", Close: "10.5", Volume: "1.5", QuoteVolume: "15.75", Confirmed: true}
}

func open(t *testing.T, dir string, demo bool) *Store {
	t.Helper()
	s, err := Open(ctx, dir, demo, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestOpenCreatesPrivateSeparateStores(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if _, err := Open(ctx, dir, false, false); err == nil || !strings.Contains(err.Error(), "no live data store") {
		t.Fatalf("missing store: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read-only open created the directory")
	}
	if _, err := Open(ctx, "relative", false, true); err == nil {
		t.Fatal("relative directory accepted")
	}
	live, demo := open(t, dir, false), open(t, dir, true)
	if live.Path() != filepath.Join(dir, "live.db") || demo.Path() != filepath.Join(dir, "demo.db") {
		t.Fatal(live.Path(), demo.Path())
	}
	for path, mode := range map[string]os.FileMode{dir: 0700, live.Path(): 0600, demo.Path(): 0600} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v %v", path, st.Mode(), err)
		}
	}
	var journal string
	if err := live.db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
		t.Fatal(journal, err)
	}
	if _, _, err := live.PutCandles(ctx, "BTC-USDT", "1m", []okx.Candle{candle(now.UnixMilli())}, "test", now); err != nil {
		t.Fatal(err)
	}
	got, err := demo.Candles(ctx, "BTC-USDT", "1m", 0, now.UnixMilli()+minute)
	if err != nil || len(got) != 0 {
		t.Fatal("demo sees live candles", got, err)
	}
	live.Close()
	again, err := Open(ctx, dir, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if got, err = again.Candles(ctx, "BTC-USDT", "1m", 0, now.UnixMilli()+minute); err != nil || len(got) != 1 {
		t.Fatal("restart lost data", got, err)
	}
}

func TestOpenRefusesOtherFiles(t *testing.T) {
	dir := t.TempDir()
	foreign, err := sql.Open("sqlite", filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = foreign.Exec("CREATE TABLE notes(x)"); err != nil {
		t.Fatal(err)
	}
	foreign.Close()
	if _, err := Open(ctx, dir, false, true); err == nil || !strings.Contains(err.Error(), "not an okx-mcp data store") {
		t.Fatalf("foreign file: %v", err)
	}
	// A demo store renamed into the live slot is refused.
	other := t.TempDir()
	open(t, other, true).Close()
	if err := os.Rename(filepath.Join(other, "demo.db"), filepath.Join(other, "live.db")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, other, false, true); err == nil || !strings.Contains(err.Error(), `environment is "demo"`) {
		t.Fatalf("environment: %v", err)
	}
	if err := os.Mkdir(filepath.Join(other, "demo.db"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, other, true, true); err == nil {
		t.Fatal("directory accepted as store")
	}
}

func TestSchemaUpgradeKeepsBackup(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir, false)
	if _, _, err := s.PutCandles(ctx, "ETH-USDT", "1h", []okx.Candle{candle(now.UnixMilli())}, "test", now); err != nil {
		t.Fatal(err)
	}
	s.Close()
	saved := migrations
	migrations = append(append([]string{}, saved...), "CREATE TABLE extra(x);")
	upgraded, err := Open(ctx, dir, false, true)
	migrations = saved
	if err != nil {
		t.Fatal(err)
	}
	upgraded.Close()
	backup := filepath.Join(dir, fmt.Sprintf("live.db.schema-%d.bak", Version()))
	st, err := os.Stat(backup)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	old, err := sql.Open("sqlite", backup)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	var version, rows int
	if err = old.QueryRow("PRAGMA user_version").Scan(&version); err != nil || version != Version() {
		t.Fatal(version, err)
	}
	if err = old.QueryRow("SELECT count(*) FROM candles").Scan(&rows); err != nil || rows != 1 {
		t.Fatal(rows, err)
	}
	// This binary refuses the newer schema instead of guessing.
	if _, err := Open(ctx, dir, false, true); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("schema %d is newer", Version()+1)) {
		t.Fatalf("newer schema: %v", err)
	}
}

func TestCandlesAreImmutable(t *testing.T) {
	s := open(t, t.TempDir(), false)
	base := now.Truncate(time.Hour).UnixMilli()
	list := []okx.Candle{candle(base), candle(base + minute), candle(base + 3*minute)}
	added, conflicts, err := s.PutCandles(ctx, "SOL-USDT", "1m", list, "okx", now)
	if err != nil || added != 3 || len(conflicts) != 0 {
		t.Fatal(added, conflicts, err)
	}
	changed := candle(base + minute)
	changed.Close = "10.2"
	added, conflicts, err = s.PutCandles(ctx, "SOL-USDT", "1m", []okx.Candle{candle(base), changed, candle(base + 2*minute)}, "okx", now)
	if err != nil || added != 1 || len(conflicts) != 1 || conflicts[0].Stored.Close != "10.5" || conflicts[0].Received.Close != "10.2" {
		t.Fatal(added, conflicts, err)
	}
	got, err := s.Candles(ctx, "SOL-USDT", "1m", base, base+4*minute)
	if err != nil || len(got) != 4 || got[base+minute].Close != "10.5" {
		t.Fatal("stored candle replaced", got, err)
	}
	recorded, total, err := s.Conflicts(ctx, 10)
	if err != nil || total != 1 || len(recorded) != 1 || recorded[0].Source != "okx" || !recorded[0].OpenTime.Equal(time.UnixMilli(base+minute)) {
		t.Fatal(recorded, total, err)
	}
	// The same conflict seen twice is recorded once.
	if err := s.RecordConflict(ctx, "SOL-USDT", "1m", candle(base+minute), changed, "okx", now); err != nil {
		t.Fatal(err)
	}
	if _, total, _ = s.Conflicts(ctx, 10); total != 1 {
		t.Fatal("duplicate conflict", total)
	}
	for _, bad := range []okx.Candle{{OpenMS: base + 4*minute, Open: "1", High: "0.5", Low: "0.4", Close: "1", Volume: "1", QuoteVolume: "1", Confirmed: true}, func() okx.Candle {
		c := candle(base + 5*minute)
		c.Confirmed = false
		return c
	}(), candle(base + 1)} {
		if _, _, err := s.PutCandles(ctx, "SOL-USDT", "1m", []okx.Candle{candle(base + 6*minute), bad}, "okx", now); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if got, _ := s.Candles(ctx, "SOL-USDT", "1m", base, base+10*minute); len(got) != 4 {
		t.Fatal("partial batch written", len(got))
	}
	for _, args := range [][2]string{{"BTC-USDT-SWAP", "1m"}, {"../x-USDT", "1m"}, {"BTC-USDT", "1w"}} {
		if _, err := s.Candles(ctx, args[0], args[1], 0, 1); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func TestSeriesGapsAndRetention(t *testing.T) {
	s := open(t, t.TempDir(), false)
	base := now.Add(-40 * 24 * time.Hour).Truncate(time.Hour).UnixMilli()
	var list []okx.Candle
	for i := int64(0); i < 10; i++ {
		if i != 3 && i != 4 && i != 7 {
			list = append(list, candle(base+i*minute))
		}
	}
	if _, _, err := s.PutCandles(ctx, "ADA-USDT", "1m", list, "okx", now); err != nil {
		t.Fatal(err)
	}
	hour := now.Truncate(time.Hour).UnixMilli()
	if _, _, err := s.PutCandles(ctx, "ADA-USDT", "1h", []okx.Candle{candle(hour - 3600000), candle(hour)}, "okx", now); err != nil {
		t.Fatal(err)
	}
	series, err := s.AllSeries(ctx)
	if err != nil || len(series) != 2 || series[0].Timeframe != "1h" || series[0].Missing != 0 || series[1].Candles != 7 || series[1].Missing != 3 {
		t.Fatalf("%+v %v", series, err)
	}
	gaps, err := s.Gaps(ctx, "ADA-USDT", "1m", 10)
	if err != nil || len(gaps) != 2 || gaps[0].Slots != 2 || gaps[0].From.UnixMilli() != base+3*minute || gaps[0].To.UnixMilli() != base+5*minute || gaps[1].Slots != 1 {
		t.Fatalf("%+v %v", gaps, err)
	}
	ticker := okx.Ticker{InstID: "ADA-USDT", Last: "0.9", Ts: okx.Text(fmt.Sprint(now.Add(-8 * 24 * time.Hour).UnixMilli()))}
	recent := ticker
	recent.Ts = okx.Text(fmt.Sprint(now.UnixMilli()))
	if n, err := s.PutTickers(ctx, []okx.Ticker{ticker, recent, recent}); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err := s.PutTickers(ctx, []okx.Ticker{{InstID: "ADA-USDT", Ts: "x"}}); err == nil {
		t.Fatal("invalid ticker accepted")
	}
	pruned, err := s.Prune(ctx, DefaultRetention, now)
	if err != nil || pruned["1m"] != 7 || pruned["1h"] != 0 || pruned["tickers"] != 1 {
		t.Fatal(pruned, err)
	}
	if left, err := s.Tickers(ctx, "ADA-USDT", now.Add(-30*24*time.Hour), now.Add(time.Second)); err != nil || len(left) != 1 || left[0].Last != "0.9" {
		t.Fatal(left, err)
	}
	if _, err := s.Prune(ctx, Retention{"2m": time.Hour}, now); err == nil {
		t.Fatal("unknown retention key accepted")
	}
}

func TestLegacyImport(t *testing.T) {
	cache := t.TempDir()
	day := now.Truncate(24 * time.Hour)
	write := func(frame, name, body string) {
		dir := filepath.Join(cache, "BTC-USDT", frame)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	good := fmt.Sprintf(`[{"open_ms":%d,"open":"10","high":"11","low":"9","close":"10.5","volume":"1.5","quote_volume":"15.75","confirmed":true},{"open_ms":%d,"open":"10","high":"11","low":"9","close":"10.5","volume":"1.5","quote_volume":"15.75","confirmed":true}]`, day.UnixMilli(), day.UnixMilli()+3600000)
	write("1h", day.Format(time.DateOnly)+".json", good)
	write("1h", day.Add(-24*time.Hour).Format(time.DateOnly)+".json", "not JSON")
	write("1h", day.Add(24*time.Hour).Format(time.DateOnly)+".json", good) // candles outside its day
	write("1h", ".candles-123", "temporary")
	write("4h", day.Format(time.DateOnly)+".json", "[]")
	if err := os.MkdirAll(filepath.Join(cache, "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	series, err := LegacySeries(cache)
	if err != nil || fmt.Sprint(series) != "[[BTC-USDT 1h] [BTC-USDT 4h]]" {
		t.Fatal(series, err)
	}
	if missing, err := LegacySeries(filepath.Join(cache, "absent")); err != nil || missing != nil {
		t.Fatal(missing, err)
	}
	s := open(t, t.TempDir(), false)
	if done, _ := s.ImportedLegacy(ctx, "BTC-USDT", "1h"); done {
		t.Fatal("imported before import")
	}
	r, err := s.ImportLegacySeries(ctx, cache, "BTC-USDT", "1h", now)
	if err != nil || r.Files != 3 || r.Candles != 2 || r.Added != 2 || len(r.Skipped) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	if done, _ := s.ImportedLegacy(ctx, "BTC-USDT", "1h"); !done {
		t.Fatal("import not recorded")
	}
	again, err := s.ImportLegacySeries(ctx, cache, "BTC-USDT", "1h", now)
	if err != nil || again.Added != 0 || len(again.Conflicts) != 0 {
		t.Fatalf("re-import %+v %v", again, err)
	}
	skipped, err := s.SkippedLegacy(ctx)
	if err != nil || len(skipped["BTC-USDT 1h"]) != 2 {
		t.Fatal(skipped, err)
	}
	if got, _ := s.Candles(ctx, "BTC-USDT", "1h", 0, now.Add(48*time.Hour).UnixMilli()); len(got) != 2 {
		t.Fatal("imported", got)
	}
}

func TestLeaseIsExclusive(t *testing.T) {
	s := open(t, t.TempDir(), false)
	a := Lease{Owner: "a", PID: 1, TTL: "2m"}
	b := Lease{Owner: "b", PID: 2, TTL: "2m"}
	if err := s.AcquireLease(ctx, "daemon", a, now); err != nil {
		t.Fatal(err)
	}
	if err := s.AcquireLease(ctx, "daemon", b, now.Add(time.Minute)); !errors.Is(err, ErrLeaseHeld) {
		t.Fatal(err)
	}
	if err := s.AcquireLease(ctx, "daemon", a, now.Add(time.Minute)); err != nil {
		t.Fatal("renewal", err)
	}
	held, err := s.ReadLease(ctx, "daemon")
	if err != nil || held.Owner != "a" || !held.Started.Equal(now) || !held.Heartbeat.Equal(now.Add(time.Minute)) {
		t.Fatal(held, err)
	}
	// A daemon that stopped renewing loses the lease.
	if err := s.AcquireLease(ctx, "daemon", b, now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.ReleaseLease(ctx, "daemon", "a"); err != nil {
		t.Fatal(err)
	}
	if held, _ = s.ReadLease(ctx, "daemon"); held == nil || held.Owner != "b" {
		t.Fatal("released another owner's lease", held)
	}
	if err := s.ReleaseLease(ctx, "daemon", "b"); err != nil {
		t.Fatal(err)
	}
	if held, _ = s.ReadLease(ctx, "daemon"); held != nil {
		t.Fatal("lease kept", held)
	}
}

// Several processes share one store: the servers write deltas while the
// daemon collects. Each handle here has its own connection.
func TestConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	base := now.Truncate(24 * time.Hour).UnixMilli()
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for w := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, err := Open(ctx, dir, false, true)
			if err != nil {
				errs <- err
				return
			}
			defer s.Close()
			for i := range 50 {
				ms := base + int64((i*4+w)%120)*minute
				if _, _, err := s.PutCandles(ctx, "XLM-USDT", "1m", []okx.Candle{candle(ms), candle(ms + 200*minute)}, "test", now); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	s := open(t, dir, false)
	if got, err := s.Candles(ctx, "XLM-USDT", "1m", base, base+400*minute); err != nil || len(got) != 240 {
		t.Fatal(len(got), err)
	}
	if problems, err := s.Check(ctx); err != nil || len(problems) != 0 {
		t.Fatal(problems, err)
	}
}

func TestRetentionSpec(t *testing.T) {
	r, err := ParseRetention(" 1m=30d, 1h=0,tickers=36h ,1d_okx=3650d")
	if err != nil || r["1m"] != 30*24*time.Hour || r["1h"] != 0 || r["tickers"] != 36*time.Hour || r["1d_okx"] != 3650*24*time.Hour {
		t.Fatal(r, err)
	}
	if r.String() != "1m=30d,1h=0d,1d_okx=3650d,tickers=36h0m0s" {
		t.Fatal(r.String())
	}
	if again, err := ParseRetention(DefaultRetention.String()); err != nil || again.String() != DefaultRetention.String() {
		t.Fatal(again, err)
	}
	for _, bad := range []string{"1w=2d", "1h", "1h=-1d", "1h=5m", "1h=2d,1h=3d", "tickers=x"} {
		if _, err := ParseRetention(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
