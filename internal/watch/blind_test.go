package watch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/datastore"
)

// downSource is a fake source whose tickers fail too when OKX is down.
type downSource struct {
	*fakeSource
	down bool
}

func (d *downSource) Last(ctx context.Context, insts []string) (map[string]float64, error) {
	if d.down {
		return nil, errors.New("request failed (check network/TLS)")
	}
	return d.fakeSource.Last(ctx, insts)
}

func TestBlindWatch(t *testing.T) {
	st := openStore(t)
	src := &downSource{fakeSource: &fakeSource{}}
	pairs := []string{"SOL-USDT", "OP-USDT"}
	for _, p := range pairs {
		add(t, st, "", p, []string{"big-move"}, false, 0, t0)
	}
	pass := func(at time.Time, dark ...string) []EventView {
		t.Helper()
		src.bars, src.fail = map[string][]Bar{}, map[string]bool{}
		for _, p := range pairs {
			src.bars[p+" 5m"], src.bars[p+" 1h"] = series("5m", at, 120, flat(10)), series("1h", at, 120, flat(10))
		}
		for _, p := range dark {
			src.fail[p] = true
		}
		src.down = len(dark) == len(pairs)
		r, err := Run(ctx, st, src, at)
		if err != nil {
			t.Fatal(err)
		}
		return r.Events
	}
	health := func(at time.Time, blind bool, want string) {
		t.Helper()
		h, err := Check(ctx, st, at)
		if err != nil || h.Blind != blind || !strings.Contains(h.Warning, want) || blind == (h.Warning == "") {
			t.Fatalf("at %s: %+v %v", at.Sub(t0), h, err)
		}
	}
	at := func(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

	// Entries that no pass ever read.
	health(at(5), false, "")
	health(at(16), true, "no pass has run")

	if ev := pass(at(20)); len(ev) != 0 {
		t.Fatal(ev)
	}
	// One failed pass is not an outage; the second, 10 minutes in, is told
	// once.
	if ev := pass(at(25), pairs...); len(ev) != 0 {
		t.Fatal(ev)
	}
	health(at(25), false, "")
	ev := pass(at(30), pairs...)
	if len(ev) != 1 || ev[0].Kind != "watch-blind" || ev[0].Severity != Action || ev[0].Entry != System || ev[0].Instrument != "*" ||
		ev[0].Message != "no market data for 10 min on 2 of 2 watched pairs (OP-USDT, SOL-USDT): crossings, touched orders and stops are not seen there. request failed (check network/TLS)" {
		t.Fatalf("%+v", ev)
	}
	health(at(30), true, "the watch is blind: no market data since 2026-12-19 12:20 UTC for OP-USDT, SOL-USDT")
	if ev := pass(at(35), pairs...); len(ev) != 0 {
		t.Fatalf("told twice: %+v", ev)
	}
	// One pair comes back, then the other.
	if ev = pass(at(40), "SOL-USDT"); len(ev) != 1 || ev[0].Kind != "watch-restored" || ev[0].Severity != Info ||
		!strings.Contains(ev[0].Message, "back after 20 min on 1 of 2 watched pairs (OP-USDT): the 5-minute candles of the gap were read") {
		t.Fatalf("%+v", ev)
	}
	health(at(40), true, "partly blind: no market data since 2026-12-19 12:20 UTC for SOL-USDT")
	if ev = pass(at(45)); len(ev) != 1 || ev[0].Kind != "watch-restored" || !strings.Contains(ev[0].Message, "(SOL-USDT)") {
		t.Fatalf("%+v", ev)
	}
	health(at(45), false, "")
	// A second outage is told again, and one longer than the candles read
	// says what was lost.
	pass(at(50), pairs...)
	if ev = pass(at(55), pairs...); len(ev) != 1 {
		t.Fatalf("%+v", ev)
	}
	if ev = pass(at(45 + 9*60)); len(ev) != 1 || !strings.Contains(ev[0].Message, "back after 9.0 h") || !strings.Contains(ev[0].Message, "check your orders on OKX") {
		t.Fatalf("%+v", ev)
	}
}

// Without any pass, only the reader can tell. Late depends on the usual
// pace: a pass an hour is not a dead daemon.
func TestCheckFollowsThePace(t *testing.T) {
	st := openStore(t)
	src := &fakeSource{}
	run := func(at time.Time) {
		t.Helper()
		src.bars = map[string][]Bar{"SOL-USDT 5m": series("5m", at, 120, flat(10)), "SOL-USDT 1h": series("1h", at, 120, flat(10))}
		if _, err := Run(ctx, st, src, at); err != nil {
			t.Fatal(err)
		}
	}
	blind := func(at time.Time) bool {
		t.Helper()
		h, err := Check(ctx, st, at)
		if err != nil {
			t.Fatal(err)
		}
		return h.Blind
	}
	if h, err := Check(ctx, st, t0); err != nil || h.Blind {
		t.Fatal("an empty list is not blind", err)
	}
	add(t, st, "", "SOL-USDT", []string{"big-move"}, false, 0, t0)
	run(t0)
	run(t0.Add(5 * time.Minute))
	if blind(t0.Add(19*time.Minute)) || !blind(t0.Add(20*time.Minute)) {
		t.Fatal("a daemon with a pass every 5 minutes is late after 15")
	}
	run(t0.Add(65 * time.Minute))
	if blind(t0.Add(180*time.Minute)) || !blind(t0.Add(216*time.Minute)) {
		t.Fatal("a pass every hour is late after two and a half")
	}
	if ok, err := st.PauseWatchEntry(ctx, "SOL-USDT", true, datastore.OriginCLI, t0); err != nil || !ok || blind(t0.Add(48*time.Hour)) {
		t.Fatal("a paused list is not blind", err)
	}
}

// OKX goes silent just after a candle closed: for five minutes the passes
// still read complete candles from the store. The outage counts from what
// was last seen, not from those passes.
func TestBlindCountsFromTheLastPrice(t *testing.T) {
	st := openStore(t)
	src := &downSource{fakeSource: &fakeSource{last: map[string]float64{"SOL-USDT": 10}}}
	add(t, st, "", "SOL-USDT", []string{"big-move"}, false, 0, t0)
	var told []int
	for m := 0; m <= 14; m++ {
		at := t0.Add(time.Duration(m) * time.Minute)
		src.down = m > 0
		src.fail = map[string]bool{"SOL-USDT": m >= 5}
		src.bars = map[string][]Bar{"SOL-USDT 5m": series("5m", at, 120, flat(10)), "SOL-USDT 1h": series("1h", at, 120, flat(10))}
		r, err := Run(ctx, st, src, at)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Events) > 0 {
			told = append(told, m)
		}
	}
	if len(told) != 1 || told[0] != 10 {
		t.Fatalf("told at minutes %v, want 10", told)
	}
}
