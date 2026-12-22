package mcpserver

import (
	"context"
	"testing"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/watch"
)

func TestWatchTools(t *testing.T) {
	isolateData(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	st, err := datastore.Open(ctx, "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	e, err := watch.NewEntry("", "SOL-USDT", []string{"big-move", "price-cross:65.16:up"}, "user", "stop F SOL-12", true, 7*24*time.Hour, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := watch.Add(ctx, st, e, false); err != nil {
		t.Fatal(err)
	}
	var alerts []datastore.WatchAlert
	for i, sev := range []string{"info", "action", "action"} {
		alerts = append(alerts, datastore.WatchAlert{Entry: "SOL-USDT", Instrument: "SOL-USDT", Detector: "big-move", Kind: "big-move",
			Severity: sev, Message: "move", Data: `{"price":64.2}`, Key: "k" + string(rune('a'+i))})
	}
	if _, err := st.RecordWatch(ctx, alerts, at); err != nil {
		t.Fatal(err)
	}
	st.Close()

	cs := connect(t, newFake(), Options{})
	list, errText := call[WatchListResult](t, cs, "watch_list", map[string]any{})
	if errText != "" || len(list.Entries) != 1 || list.LastEventID != 3 || list.Runner.Running || list.Note == "" {
		t.Fatalf("%+v %s", list, errText)
	}
	if got := list.Entries[0]; got.Detectors[1] != "price-cross:65.16:up" || !got.Held || got.Expires != "2026-12-26T12:00:00Z" || got.Note != "stop F SOL-12" {
		t.Fatalf("%+v", got)
	}
	ev, errText := call[WatchEventsResult](t, cs, "get_watch_events", map[string]any{"severity": "action", "limit": 1})
	if errText != "" || len(ev.Events) != 1 || ev.Events[0].ID != 2 || !ev.More || ev.NextAfter != 2 || ev.Events[0].Data["price"] != 64.2 {
		t.Fatalf("%+v %s", ev, errText)
	}
	ev, _ = call[WatchEventsResult](t, cs, "get_watch_events", map[string]any{"after": ev.NextAfter, "severity": "action"})
	if len(ev.Events) != 1 || ev.Events[0].ID != 3 || ev.More || ev.NextAfter != 3 {
		t.Fatalf("%+v", ev)
	}
	for _, bad := range []map[string]any{{"severity": "urgent"}, {"limit": 501}, {"after": -1}, {"since": "yesterday"}} {
		if _, errText := call[WatchEventsResult](t, cs, "get_watch_events", bad); errText == "" {
			t.Errorf("accepted %v", bad)
		}
	}
}
