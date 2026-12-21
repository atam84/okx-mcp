package journal

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

func reconcileFixture(t *testing.T) (*datastore.Store, *fakeOKX) {
	t.Helper()
	st := store(t)
	ms := now.UnixMilli()
	old := ms - 3_600_000
	for _, o := range []datastore.JournalOrder{
		{Kind: "order", OrderID: "21", ClientID: "mcpA", Instrument: "ARB-USDT", InstType: okx.InstSpot, Tag: "T-ARB-2", Side: "sell", Price: "0.6", Size: "10", State: "live"},
		{Kind: "order", OrderID: "22", ClientID: "mcpB", Instrument: "SOL-USDT", InstType: okx.InstSpot, Tag: "F-SOL-2", Side: "buy", Price: "100", Size: "1", State: "live"},
		{Kind: "order", OrderID: "23", Instrument: "ETH-USDT", InstType: okx.InstSpot, Tag: "G-ETH", Side: "buy", Price: "3000", Size: "0.01", State: "live"},
		{Kind: "order", OrderID: "24", Instrument: "BTC-USDT", InstType: okx.InstSpot, Tag: "T-BTC-1", Side: "sell", Price: "100000", Size: "0.001", State: "live"},
		{Kind: "algo", OrderID: "A5", ClientID: "mcpE", Instrument: "SOL-USDT", InstType: okx.InstSpot, Tag: "F-SOL-3", Side: "buy", TriggerPrice: "90", Size: "1", State: "live"},
		{Kind: "order", OrderID: "26", ClientID: "mcpF", AttachClientID: "mcpFa", Instrument: "ADA-USDT", InstType: okx.InstSpot, Tag: "G-ADA", Side: "buy", Price: "1", Size: "5", State: "filled"},
	} {
		o.CreatedMS, o.UpdatedMS = old, old
		if _, err := st.RecordOrder(ctx, "acct", o, "intent", ""); err != nil {
			t.Fatal(err)
		}
	}
	// Sent 30 seconds ago, OKX's answer not recorded yet.
	if _, err := st.RecordOrder(ctx, "acct", datastore.JournalOrder{Kind: "order", ClientID: "mcpG", Instrument: "ARB-USDT", State: "pending", CreatedMS: ms - 30_000}, "intent", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutFills(ctx, "acct", []datastore.JournalFill{{BillID: "b0", OrderID: "21", Instrument: "ARB-USDT", Side: "sell", Price: "0.6", Size: "1", TsMS: old}}); err != nil {
		t.Fatal(err)
	}
	created := okx.Text(strconv.FormatInt(old, 10))
	ex := &fakeOKX{
		pending: []okx.Order{
			{OrdID: "21", ClOrdID: "mcpA", InstID: "ARB-USDT", InstType: okx.InstSpot, Side: "sell", OrdType: "limit", State: "live", Px: "0.60", Sz: "10", AccFillSz: "0", CTime: created},
			{OrdID: "23", InstID: "ETH-USDT", InstType: okx.InstSpot, Side: "buy", OrdType: "limit", State: "partially_filled", Px: "3000", Sz: "0.01", AccFillSz: "0.005", CTime: created},
			{OrdID: "24", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "sell", OrdType: "limit", State: "live", Px: "101000", Sz: "0.001", AccFillSz: "0", CTime: created},
			{OrdID: "27", InstID: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", OrdType: "limit", State: "live", Px: "90", Sz: "1", AlgoID: "A5", AlgoClOrdID: "mcpE", CTime: created},
			{OrdID: "28", InstID: "DOGE-USDT", InstType: okx.InstSpot, Side: "buy", OrdType: "limit", State: "live", Px: "0.1", Sz: "100", Tag: "APP", CTime: created},
		},
		algos: map[string][]okx.AlgoOrder{"conditional,oco": {
			{AlgoID: "A6", AlgoClOrdID: "mcpFa", InstID: "ADA-USDT", InstType: okx.InstSpot, OrdType: "conditional", Side: "sell", State: "live", Sz: "5", SlTriggerPx: "0.9", CTime: created},
		}},
		details: map[string]okx.Order{"22mcpB": {OrdID: "22", InstID: "SOL-USDT", State: "filled", AccFillSz: "1", AvgPx: "99.9", UTime: okx.Text(strconv.FormatInt(ms-60_000, 10))}},
		fills: map[string][]okx.Fill{okx.InstSpot: {
			{BillID: "b1", OrdID: "22", ClOrdID: "mcpB", InstID: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", FillPx: "99.9", FillSz: "1", Fee: "-0.001", FeeCcy: "SOL", Ts: okx.Text(strconv.FormatInt(ms-60_000, 10))},
			{BillID: "b0", OrdID: "21", InstID: "ARB-USDT", InstType: okx.InstSpot, Side: "sell", FillPx: "0.6", FillSz: "1", Ts: created},
		}},
	}
	return st, ex
}

func TestReconcileJournal(t *testing.T) {
	st, ex := reconcileFixture(t)
	before, _ := st.JournalOrders(ctx, "acct", 0, 0)
	r, err := Reconcile(ctx, st, ex, ReconcileOptions{Account: "acct", Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != "journal" || r.InSync || r.Expected != 5 || r.OpenOnOKX != 6 || r.Matched != 3 || r.InFlight != 1 || r.Truncated {
		t.Fatalf("summary: %+v", r)
	}
	if r.Requests != 7 { // open orders, three algo groups, one lookup, two fill markets
		t.Errorf("requests %d: %v", r.Requests, ex.requests)
	}
	missing := map[string]Missing{}
	for _, m := range r.Missing {
		missing[m.Expected.OrderID] = m
	}
	if m := missing["22"]; m.OKXState != "filled" || m.Filled != "1" || m.AveragePrice != "99.9" || m.Expected.Tag != "F-SOL-2" || m.Updated == "" {
		t.Errorf("filled order: %+v", m)
	}
	if m := missing["A5"]; m.OKXState != "triggered" || len(r.Missing) != 2 {
		t.Errorf("algo: %+v", r.Missing)
	}
	diffs := map[string][]FieldDiff{}
	for _, d := range r.Differences {
		diffs[d.OKX.OrderID] = d.Fields
	}
	if len(diffs) != 2 || len(diffs["23"]) != 2 || diffs["23"][0].Field != "filled" || diffs["23"][1].Field != "state" ||
		len(diffs["24"]) != 1 || diffs["24"][0] != (FieldDiff{"price", "100000", "101000"}) {
		t.Errorf("differences: %+v", r.Differences)
	}
	if len(r.Unexpected) != 1 || r.Unexpected[0].OrderID != "28" || r.Unexpected[0].Journal != "not_journaled" || r.Unexpected[0].Tag != "APP" {
		t.Errorf("unexpected: %+v", r.Unexpected)
	}
	links := map[string]string{}
	for _, l := range r.OpenedByExpected {
		links[l.OrderID] = l.From
	}
	if links["27"] != "placed by algo order A5" || links["A6"] != "TP/SL attached to order 26" {
		t.Errorf("linked: %+v", r.OpenedByExpected)
	}
	if r.FillsChecked != 2 || r.UnjournaledTotal != 1 || !r.UnjournaledFills[0].OrderKnown || r.UnjournaledFills[0].Tag != "F-SOL-2" {
		t.Errorf("fills: %+v", r.UnjournaledFills)
	}
	after, _ := st.JournalOrders(ctx, "acct", 0, 0)
	for i := range before {
		if before[i] != after[i] {
			t.Errorf("reconcile changed the journal: %+v -> %+v", before[i], after[i])
		}
	}
}

func TestReconcileListFlagsRemovedOrder(t *testing.T) {
	st, ex := reconcileFixture(t)
	ex.fills = nil
	open := []Expected{
		{OrderID: "21", Instrument: "ARB-USDT", Side: "sell", Price: "0.6", Size: "10"},
		{OrderID: "23", Instrument: "ETH-USDT", Price: "3000", Size: "0.01", Filled: "0.005"},
		{OrderID: "24", Instrument: "BTC-USDT", Price: "101000"},
		{OrderID: "27", Instrument: "SOL-USDT"},
		{OrderID: "28", Instrument: "DOGE-USDT", Tag: "X-DOGE"},
		{Kind: "algo", ClientID: "mcpFa", Instrument: "ADA-USDT", TriggerPrice: "0.9"},
	}
	parsed, err := ParseExpected(open)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Reconcile(ctx, st, ex, ReconcileOptions{Account: "acct", Expected: parsed, Now: func() time.Time { return now }})
	if err != nil || !r.InSync || r.Source != "list" || r.Matched != 6 {
		t.Fatalf("full list: %+v %v", r, err)
	}
	// The okx-trading check: drop one order from the expected list.
	parsed, _ = ParseExpected(append(append([]Expected{}, open[:2]...), open[3:]...))
	r, err = Reconcile(ctx, st, ex, ReconcileOptions{Account: "acct", Expected: parsed, Now: func() time.Time { return now }})
	if err != nil || r.InSync || len(r.Unexpected) != 1 || r.Unexpected[0].OrderID != "24" || r.Unexpected[0].Journal != "live" || r.Unexpected[0].Tag != "T-BTC-1" {
		t.Fatalf("removed order: %+v %v", r.Unexpected, err)
	}
	// An order the list holds and OKX does not know.
	parsed, _ = ParseExpected(append(open, Expected{OrderID: "99", Instrument: "ARB-USDT", Tag: "T-ARB-9"}))
	r, _ = Reconcile(ctx, st, ex, ReconcileOptions{Account: "acct", Expected: parsed, Now: func() time.Time { return now }})
	if r.InSync || len(r.Missing) != 1 || r.Missing[0].OKXState != "not_found" || r.Missing[0].Expected.Tag != "T-ARB-9" {
		t.Fatalf("unknown order: %+v", r.Missing)
	}
}

func TestParseExpected(t *testing.T) {
	for _, c := range []struct {
		in   Expected
		want string
	}{
		{Expected{Instrument: "ARB-USDT"}, "order_id or client_order_id"},
		{Expected{OrderID: "1", Instrument: "ARB-USDT", Kind: "spot"}, "kind"},
		{Expected{OrderID: "x1", Instrument: "ARB-USDT"}, "order_id"},
		{Expected{ClientID: "a-b", Instrument: "ARB-USDT"}, "client_order_id"},
		{Expected{OrderID: "1"}, "instrument"},
		{Expected{OrderID: "1", Instrument: "ARB-USDT", Side: "long"}, "side"},
		{Expected{OrderID: "1", Instrument: "ARB-USDT", Price: "1/3"}, "price"},
		{Expected{OrderID: "1", Instrument: "ARB-USDT", Size: "-1"}, "size"},
		{Expected{OrderID: "1", Instrument: "ARB-USDT", State: "filled"}, "open state"},
		{Expected{OrderID: "1", Instrument: "ARB-USDT", Tag: "T ARB"}, "tag"},
	} {
		if _, err := ParseExpected([]Expected{c.in}); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v", c.in, err)
		}
	}
	if _, err := ParseExpected([]Expected{{OrderID: "1", Instrument: "A-B"}, {OrderID: "1", Instrument: "A-B"}}); err == nil {
		t.Error("duplicate accepted")
	}
	got, err := ParseExpected([]Expected{{OrderID: "1", Instrument: " arb-usdt ", Side: "SELL", Tag: "T-ARB-1"}})
	if err != nil || got[0].Kind != "order" || got[0].Instrument != "ARB-USDT" || got[0].Side != "sell" || got[0].Tag != "T-ARB-1" {
		t.Fatal(got, err)
	}
}
