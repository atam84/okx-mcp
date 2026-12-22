package mcpserver

import (
	"context"
	"strings"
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
	if _, err := watch.Add(ctx, st, e, false, datastore.OriginCLI); err != nil {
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

func TestWatchWriteTools(t *testing.T) {
	isolateData(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	// Without -enable-watch-write the tools do not exist.
	ro := connect(t, newFake(), Options{Now: func() time.Time { return at }})
	tools, err := ro.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "watch_add" || tool.Name == "ack_watch_event" {
			t.Fatal(tool.Name, "must be absent by default")
		}
	}
	if list, _ := call[WatchListResult](t, ro, "watch_list", map[string]any{}); list.CanChange {
		t.Fatal("can_change without the option")
	}

	cs := connect(t, newFake(), Options{WatchWrite: true, Now: func() time.Time { return at }})
	added, errText := call[WatchAddResult](t, cs, "watch_add", map[string]any{"instrument": "sol-usdt", "detectors": []string{"price-cross:65.16:up", "big-move"},
		"note": "stop F SOL-12", "tags": []string{"F-SOL-12"}, "held": true})
	if errText != "" || added.Replaced || added.Entry.Source != "agent" || added.Entry.Expires != "2026-12-26T12:00:00Z" || added.Entry.Tags[0] != "F-SOL-12" {
		t.Fatalf("%+v %s", added, errText)
	}
	for _, bad := range []map[string]any{
		{"instrument": "SOL-USDT", "detectors": []string{"big-move"}},                        // exists
		{"instrument": "SOL-USDT", "detectors": []string{"big-move"}, "id": "x", "ttl": "0"}, // must expire
		{"instrument": "SOL-USDT-SWAP", "detectors": []string{"big-move"}},
		{"instrument": "ETH-USDT", "detectors": []string{"nope"}},
		{"instrument": "ETH-USDT", "detectors": []string{"big-move"}, "tags": []string{"a b"}},
		{"instrument": "ETH-USDT", "detectors": []string{"big-move"}, "note": "line\nbreak"},
	} {
		if _, errText := call[WatchAddResult](t, cs, "watch_add", bad); errText == "" {
			t.Errorf("accepted %v", bad)
		}
	}
	if r, errText := call[WatchAddResult](t, cs, "watch_add", map[string]any{"instrument": "SOL-USDT", "detectors": []string{"rsi"}, "replace": true, "ttl": "12h"}); errText != "" || !r.Replaced || r.Entry.Expires != "2026-12-20T00:00:00Z" {
		t.Fatalf("%+v %s", r, errText)
	}
	if r, errText := call[WatchPauseResult](t, cs, "watch_pause", map[string]any{"id": "SOL-USDT"}); errText != "" || !r.Entry.Paused {
		t.Fatalf("%+v %s", r, errText)
	}
	if r, _ := call[WatchPauseResult](t, cs, "watch_pause", map[string]any{"id": "SOL-USDT", "paused": false}); r.Entry.Paused {
		t.Fatal("resume")
	}
	list, _ := call[WatchListResult](t, cs, "watch_list", map[string]any{})
	if !list.CanChange || len(list.Entries) != 1 || list.Entries[0].Paused || list.Entries[0].Detectors[0] != "rsi:25:-8:78:10" {
		t.Fatalf("%+v", list)
	}

	st, err := datastore.Open(ctx, "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordWatch(ctx, []datastore.WatchAlert{{Entry: "SOL-USDT", Instrument: "SOL-USDT", Detector: "rsi", Kind: "oversold-dip", Severity: "action", Message: "dip", Key: "k1"},
		{Entry: "SOL-USDT", Instrument: "SOL-USDT", Detector: "rsi", Kind: "oversold-dip", Severity: "action", Message: "dip", Key: "k2"}}, at); err != nil {
		t.Fatal(err)
	}
	st.Close()
	ack, errText := call[AckResult](t, cs, "ack_watch_event", map[string]any{"ids": []int64{1, 1, 7}, "note": "checked get_order: still open"})
	if errText != "" || len(ack.Acknowledged) != 1 || ack.Acknowledged[0] != 1 || len(ack.Skipped) != 1 || ack.Skipped[0] != 7 {
		t.Fatalf("%+v %s", ack, errText)
	}
	if again, _ := call[AckResult](t, cs, "ack_watch_event", map[string]any{"ids": []int64{1}}); len(again.Acknowledged) != 0 {
		t.Fatal("an event keeps its first acknowledgment")
	}
	ev, _ := call[WatchEventsResult](t, cs, "get_watch_events", map[string]any{"unacked": true})
	if len(ev.Events) != 1 || ev.Events[0].ID != 2 {
		t.Fatalf("%+v", ev)
	}
	ev, _ = call[WatchEventsResult](t, cs, "get_watch_events", map[string]any{})
	if ev.Events[0].AckOrigin != "mcp" || ev.Events[0].AckNote != "checked get_order: still open" || ev.Events[0].Acked == "" {
		t.Fatalf("%+v", ev.Events[0])
	}
	if r, errText := call[WatchRemoveResult](t, cs, "watch_remove", map[string]any{"id": "SOL-USDT"}); errText != "" || r.Removed.Instrument != "SOL-USDT" {
		t.Fatalf("%+v %s", r, errText)
	}
	if _, errText := call[WatchRemoveResult](t, cs, "watch_remove", map[string]any{"id": "SOL-USDT"}); errText == "" {
		t.Fatal("removing a missing entry")
	}
	if _, errText := call[AckResult](t, cs, "ack_watch_event", map[string]any{"ids": []int64{}}); errText == "" {
		t.Fatal("empty ack")
	}

	// Every change is logged with its origin.
	st = openStore(t, false)
	changes, err := st.WatchChanges(ctx, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range changes {
		got = append(got, c.Origin+" "+c.Action+" "+c.Entry)
	}
	want := []string{"mcp remove SOL-USDT", "mcp ack ", "mcp resume SOL-USDT", "mcp pause SOL-USDT", "mcp replace SOL-USDT", "mcp add SOL-USDT"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("changes %v", got)
	}
}
