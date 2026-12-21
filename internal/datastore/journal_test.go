package datastore

import (
	"database/sql"
	"testing"

	"okx-mcp/internal/okx"
)

func TestJournalKeepsLocalFields(t *testing.T) {
	s := open(t, t.TempDir(), true)
	at := now.UnixMilli()
	id, err := s.RecordOrder(ctx, "acct", JournalOrder{Kind: "order", ClientID: "mcp1", Instrument: "ARB-USDT", Tool: "place_order",
		Tag: "T-ARB-4", OKXTag: "TARB4", Side: "sell", Size: "10", Price: "0.5", Reason: "tier 4", State: "pending", CreatedMS: at, UpdatedMS: at}, "intent", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateOrder(ctx, id, OrderChange{OrderID: "111", State: "live"}, at+1, "accepted", ""); err != nil {
		t.Fatal(err)
	}
	// OKX reports the order by its ID without the local fields.
	added, changed, err := s.ObserveOrder(ctx, "acct", JournalOrder{Kind: "order", OrderID: "111", ClientID: "mcp1", Instrument: "ARB-USDT",
		InstType: "SPOT", Tool: "okx", Side: "sell", State: "filled", Filled: "10", AvgPrice: "0.5", Fee: "-0.005", FeeCcy: "USDT", CreatedMS: at}, at+2)
	if err != nil || added || !changed {
		t.Fatal(added, changed, err)
	}
	o, found, err := s.FindOrder(ctx, "acct", "order", "111", "")
	if err != nil || !found {
		t.Fatal(found, err)
	}
	if o.Tag != "T-ARB-4" || o.Tool != "place_order" || o.Reason != "tier 4" || o.State != "filled" || o.Filled != "10" || o.InstType != "SPOT" {
		t.Fatalf("%+v", o)
	}
	// The same observation again changes nothing.
	if added, changed, err = s.ObserveOrder(ctx, "acct", JournalOrder{Kind: "order", OrderID: "111", ClientID: "mcp1", Instrument: "ARB-USDT",
		InstType: "SPOT", Tool: "okx", Side: "sell", State: "filled", Filled: "10", AvgPrice: "0.5", Fee: "-0.005", FeeCcy: "USDT", CreatedMS: at}, at+3); err != nil || added || changed {
		t.Fatal(added, changed, err)
	}
	events, err := s.JournalEvents(ctx, id)
	if err != nil || len(events) != 3 || events[0].Event != "intent" || events[2].Detail != "live -> filled" {
		t.Fatal(events, err)
	}
	// Another account does not see it.
	if _, found, _ := s.FindOrder(ctx, "other", "order", "111", ""); found {
		t.Fatal("accounts must stay separate")
	}
	if list, err := s.JournalOrders(ctx, "acct", 0, 0); err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
}

func TestJournalFillsAndLabels(t *testing.T) {
	s := open(t, t.TempDir(), true)
	fill := JournalFill{BillID: "b1", InstType: "SPOT", Instrument: "ARB-USDT", TradeID: "t1", OrderID: "111", Side: "sell", Price: "0.5", Size: "10", Fee: "-0.005", FeeCcy: "USDT", TsMS: now.UnixMilli()}
	for want := 1; want >= 0; want-- {
		if n, err := s.PutFills(ctx, "acct", []JournalFill{fill}); err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	if _, err := s.PutFills(ctx, "acct", []JournalFill{{BillID: "b2"}}); err == nil {
		t.Fatal("an incomplete fill must be refused")
	}
	if ok, err := s.HasFill(ctx, "acct", "b1"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if list, err := s.JournalFills(ctx, "acct", 0, 0); err != nil || len(list) != 1 || list[0] != fill {
		t.Fatal(list, err)
	}
	if _, err := s.PutLabels(ctx, "acct", []Label{{OrderID: "111", Tag: "T-ARB-4"}, {OrderID: "112", Tag: "T-ARB-4", Closes: "111"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PutLabels(ctx, "acct", []Label{{OrderID: "111", Tag: "T-ARB-5"}, {OrderID: "112"}}); err != nil {
		t.Fatal(err)
	}
	labels, err := s.Labels(ctx, "acct")
	if err != nil || len(labels) != 1 || labels["111"].Tag != "T-ARB-5" {
		t.Fatal(labels, err)
	}
	totals, err := s.JournalTotals(ctx)
	if err != nil || totals != (JournalCounts{Orders: 0, Fills: 1, Labels: 1}) {
		t.Fatal(totals, err)
	}
}

// A store created by the first schema is upgraded with its candles.
func TestJournalUpgradeKeepsCandles(t *testing.T) {
	dir := t.TempDir()
	saved := migrations
	migrations = saved[:1]
	s, err := Open(ctx, dir, false, true)
	if err != nil {
		migrations = saved
		t.Fatal(err)
	}
	_, _, err = s.PutCandles(ctx, "ETH-USDT", "1h", []okx.Candle{candle(now.Truncate(3600e9).UnixMilli())}, "test", now)
	s.Close()
	migrations = saved
	if err != nil {
		t.Fatal(err)
	}
	s = open(t, dir, false)
	if got, err := s.Candles(ctx, "ETH-USDT", "1h", 0, now.UnixMilli()+1); err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if _, err := s.RecordOrder(ctx, "acct", JournalOrder{Kind: "order", ClientID: "c", Instrument: "ETH-USDT", State: "pending", CreatedMS: 1}, "intent", ""); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", dir+"/live.db.schema-1.bak")
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	var n int
	if err := old.QueryRow("SELECT count(*) FROM sqlite_schema WHERE name='journal_orders'").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
