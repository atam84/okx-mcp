package datastore

import (
	"testing"
	"time"
)

func TestWatchTablesPrune(t *testing.T) {
	s := open(t, t.TempDir(), true)
	at := now
	if _, err := s.AddWatchEntry(ctx, WatchEntry{ID: "a", Instrument: "SOL-USDT", Detectors: `["big-move"]`, Source: "user", AddedMS: at.UnixMilli(), UpdatedMS: at.UnixMilli(), ExpiresMS: at.Add(time.Hour).UnixMilli()}, false, OriginCLI); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddWatchEntry(ctx, WatchEntry{ID: "a", Instrument: "SOL-USDT", Detectors: `["rsi"]`, Source: "user"}, false, OriginCLI); err != ErrWatchExists {
		t.Fatalf("duplicate: %v", err)
	}
	alert := WatchAlert{Entry: "a", Instrument: "SOL-USDT", Detector: "big-move", Kind: "big-move", Severity: "action", Message: "m", Key: "a:k", Cooldown: 4 * time.Hour}
	if ev, err := s.RecordWatch(ctx, []WatchAlert{alert, alert}, at); err != nil || len(ev) != 1 || ev[0].Data != "{}" {
		t.Fatalf("one event per key in a pass: %+v %v", ev, err)
	}
	if ev, _ := s.RecordWatch(ctx, []WatchAlert{alert}, at.Add(4*time.Hour-time.Second)); len(ev) != 0 {
		t.Fatal("inside the cooldown")
	}
	if ev, _ := s.RecordWatch(ctx, []WatchAlert{alert}, at.Add(4*time.Hour)); len(ev) != 1 || ev[0].ID != 2 {
		t.Fatalf("after the cooldown: %+v", ev)
	}
	if err := s.SetWatchState(ctx, map[string]string{"since:SOL-USDT": "1"}, at); err != nil {
		t.Fatal(err)
	}
	expired, err := s.PruneWatch(ctx, at.Add(2*time.Hour), 90*24*time.Hour, 8*24*time.Hour)
	if err != nil || len(expired) != 1 || expired[0] != "a" {
		t.Fatal(expired, err)
	}
	if changes, err := s.WatchChanges(ctx, 0, 10); err != nil || len(changes) != 2 || changes[0].Origin != OriginExpiry || changes[0].Action != "expire" || changes[1].Action != "add" {
		t.Fatalf("expiry must be logged: %+v %v", changes, err)
	}
	if _, err := s.AddWatchEntry(ctx, WatchEntry{ID: "b", Instrument: "ETH-USDT", Detectors: `["rsi"]`, Source: "user"}, false, "web"); err == nil {
		t.Fatal("unknown origin")
	}
	if _, err := s.PruneWatch(ctx, at.Add(91*24*time.Hour), 90*24*time.Hour, 8*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	if changes, _ := s.WatchChanges(ctx, 0, 10); len(changes) != 0 {
		t.Fatal("old changes must be pruned with the events")
	}
	c, err := s.WatchTotals(ctx)
	if err != nil || c.Entries != 0 || c.Events != 0 {
		t.Fatal(c, err)
	}
	if _, ok, _ := s.WatchState(ctx, "since:SOL-USDT"); ok {
		t.Fatal("old state must be pruned")
	}
	// The fired key is gone: the same alert is new again.
	if ev, _ := s.RecordWatch(ctx, []WatchAlert{alert}, at.Add(91*24*time.Hour)); len(ev) != 1 {
		t.Fatal("pruned key")
	}
	if id, err := s.LastWatchEvent(ctx); err != nil || id != 3 {
		t.Fatal(id, err)
	}
}
