package orderbook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const (
	pair = "BTC-USDT"
	bids = `[["9","1","0","1"],["10","2","0","2"],["9.99","3","0","1"]]`
	asks = `[["11","1","0","1"],["10.1","5","0","2"]]`
)

func event(at time.Time, action string, prev, seq int64, bid, ask string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"arg":{"channel":"books","instId":"BTC-USDT"},"action":%q,"data":[{"ts":"%d","seqId":%d,"prevSeqId":%d,"bids":%s,"asks":%s}]}`, action, at.UnixMilli(), seq, prev, bid, ask))
}

func TestLevelsReplacementAndMaintenanceReset(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	var views []View
	c, err := (Stream{Instrument: pair, Depth: 2, Updates: -1}).consumer(func(v View) error { views = append(views, v); return nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []json.RawMessage{
		event(at, "snapshot", -1, 10, bids, asks),
		event(at, "update", 10, 15, `[["10.00","0","0","0"],["9.99","4","0","1"]]`, `[["10.02","2","0","1"]]`),
		event(at, "update", 15, 15, "[]", "[]"),
		event(at, "update", 15, 3, "[]", `[["10.02","0.000","0","0"]]`),
		event(at, "update", 3, 5, `[["10.000000000000000001","3","0","1"],["10","1","0","1"]]`, "[]"),
	} {
		if done, err := c.process(record{ReceivedAt: at, Message: raw}); done || err != nil {
			t.Fatalf("process: %v %v", done, err)
		}
	}
	if !slices.Equal(views[0].Bids, []Level{{"10", "2"}, {"9.99", "3"}}) ||
		!slices.Equal(views[1].Bids, []Level{{"9.99", "4"}, {"9", "1"}}) ||
		views[1].Asks[0].Price != "10.02" || views[3].Asks[0].Price != "10.1" ||
		views[4].Bids[0].Price != "10.000000000000000001" || views[4].Sequence != 5 {
		t.Fatalf("unexpected book states: %+v", views)
	}
}

func TestInvalidEventsCannotBeUsed(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	for name, raw := range map[string]json.RawMessage{
		"gap":                  event(at, "update", 12, 13, "[]", "[]"),
		"equal ID with change": event(at, "update", 10, 10, bids, "[]"),
		"stale":                event(at.Add(-16*time.Second), "snapshot", -1, 10, bids, asks),
		"future":               event(at.Add(3*time.Second), "snapshot", -1, 10, bids, asks),
		"backward":             event(at.Add(-time.Second), "update", 10, 11, "[]", "[]"),
		"crossed":              event(at, "update", 10, 11, `[["11","1","0","1"]]`, "[]"),
		"bad row":              event(at, "update", 10, 11, `[["11"]]`, "[]"),
		"empty":                event(at, "snapshot", -1, 1, "[]", asks),
		"negative":             event(at, "update", 10, 11, `[["9","-1","0","1"]]`, "[]"),
		"fraction":             event(at, "update", 10, 11, `[["9/2","1","0","1"]]`, "[]"),
		"bad snapshot":         event(at, "snapshot", 10, 11, bids, asks),
		"no sequence":          json.RawMessage(`{"data":[{}],"action":"update"}`),
	} {
		t.Run(name, func(t *testing.T) {
			b := book{}
			apply := func(raw json.RawMessage) error {
				var m message
				if err := json.Unmarshal(raw, &m); err != nil {
					t.Fatal(err)
				}
				return b.apply(m, at, 2)
			}
			if err := apply(event(at, "snapshot", -1, 10, bids, asks)); err != nil {
				t.Fatal(err)
			}
			if err := apply(raw); err == nil {
				t.Fatal("accepted invalid message")
			}
			if err := apply(event(at, "update", 10, 12, bids, asks)); err == nil {
				t.Fatal("used a book after losing sync")
			}
		})
	}
}

func TestReconnectRequiresNewSnapshotAndReplays(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("OK-ACCESS-KEY") != "" || r.Header.Get("Authorization") != "" {
			t.Error("authentication leaked")
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx := r.Context()
		_, sub, err := conn.Read(ctx)
		if err != nil || string(sub) != `{"op":"subscribe","args":[{"channel":"books","instId":"BTC-USDT"}]}` {
			t.Errorf("subscription: %s %v", sub, err)
			return
		}
		send := func(data []byte) {
			if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
				t.Error(err)
			}
		}
		send([]byte(`{"event":"subscribe","arg":{"channel":"books","instId":"BTC-USDT"}}`))
		now := time.Now()
		switch calls.Add(1) {
		case 1:
			send(event(now, "snapshot", -1, 10, bids, asks))
			send(event(now, "update", 11, 12, "[]", "[]")) // gap, cannot emit 12
		case 2:
			send(event(now, "update", 10, 13, "[]", "[]")) // no snapshot on the new connection
		case 3:
			send(event(now, "snapshot", -1, 20, bids, asks))
			// Abrupt disconnect before the requested update.
		case 4:
			send(event(now, "snapshot", -1, 30, `[["7","1","0","1"]]`, asks))
			send(event(now, "update", 30, 32, `[["8","2","0","1"]]`, "[]"))
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var archive bytes.Buffer
	var got, offline []View
	stream := Stream{Instrument: pair, Depth: 10, Updates: 1, Record: &archive}
	err := stream.watch(ctx, func(v View) error { got = append(got, v); return nil }, "wss"+strings.TrimPrefix(server.URL, "https"), server.Client(), time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0].Sequence != 10 || got[1].Sequence != 20 || got[2].Sequence != 30 || got[3].Sequence != 32 ||
		got[3].Resyncs != 2 || !slices.Equal(got[3].Bids, []Level{{"8", "2"}, {"7", "1"}}) {
		t.Fatalf("invalid reconnect states: %+v", got)
	}
	stream.Record = nil
	stream.Updates = -1
	err = stream.Replay(ctx, &archive, func(v View) error { offline = append(offline, v); return nil })
	if err != nil || !reflect.DeepEqual(got, offline) {
		t.Fatalf("offline replay differs: %v %+v", err, offline)
	}
}

func TestReplayRejectsBadCaptures(t *testing.T) {
	at := time.Unix(1700000000, 0).UTC()
	line := func(raw json.RawMessage) string {
		data, _ := json.Marshal(record{ReceivedAt: at, Message: raw})
		return string(data) + "\n"
	}
	snapshot := line(event(at, "snapshot", -1, 10, bids, asks))
	for _, data := range []string{"", "{", strings.ReplaceAll(snapshot, pair, "ETH-USDT"), strings.ReplaceAll(snapshot, "books", "trades"),
		strings.ReplaceAll(snapshot, `"demo":false`, `"demo":true`), snapshot + line(event(at, "update", 11, 12, "[]", "[]")), line(event(at, "update", 10, 11, "[]", "[]"))} {
		stream := Stream{Instrument: pair, Depth: 1, Updates: -1}
		if err := stream.Replay(t.Context(), strings.NewReader(data), func(View) error { return nil }); err == nil {
			t.Errorf("accepted: %s", data)
		}
	}
	stream := Stream{Instrument: pair, Depth: 1, Updates: 1}
	if err := stream.Replay(t.Context(), strings.NewReader(snapshot), func(View) error { return nil }); err == nil {
		t.Error("truncated capture")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := stream.Replay(ctx, strings.NewReader(snapshot), func(View) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Errorf("cancellation: %v", err)
	}
}
