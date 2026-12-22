package journal

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

var (
	ctx = context.Background()
	now = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
)

func store(t *testing.T) *datastore.Store {
	t.Helper()
	s, err := datastore.Open(ctx, t.TempDir(), true, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestParseTag(t *testing.T) {
	for in, want := range map[string]string{"T-ARB-4": "TARB4", "S-20261216-SOL-12": "S20261216SOL12", "G-ETH": "GETH",
		"F-SOL-2026-12-21-long_1": "FSOL20261221long", " x ": "x", "": ""} {
		if _, compact, err := ParseTag(in); err != nil || compact != want {
			t.Errorf("%q: %q %v", in, compact, err)
		}
	}
	for _, bad := range []string{"-T", "T ARB", "T/ARB", "é", string(make([]byte, 49))} {
		if _, _, err := ParseTag(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if Strategy("T-ARB-4") != "T" || Strategy("GETH") != "GETH" || Strategy("") != Untagged {
		t.Fatal("strategy is the prefix before the first dash")
	}
}

func TestResolveInheritsAndLabels(t *testing.T) {
	orders := []datastore.JournalOrder{
		{Kind: "order", OrderID: "1", Tag: "T-ARB-1", State: "filled"},
		{Kind: "algo", OrderID: "A9", ClientID: "c9", Tag: "F-SOL-2", Closes: "77", State: "triggered"},
		{Kind: "order", OrderID: "2", ParentAlgoID: "A9", State: "filled"},
		{Kind: "order", OrderID: "3", ParentAlgoClientID: "c9", State: "filled"},
		{Kind: "order", OrderID: "4", OKXTag: "TARB4", State: "live"},
		{Kind: "order", OrderID: "5", State: "live"},
		{Kind: "order", OrderID: "6", AttachClientID: "att6", Tag: "G-ETH", State: "filled"},
		{Kind: "order", OrderID: "7", ParentAlgoClientID: "att6", State: "filled"},
	}
	labels := map[string]datastore.Label{"1": {OrderID: "1", Tag: "T-ARB-9"}, "5": {OrderID: "5", Tag: "T-UNI-2", Closes: "55"}}
	got := Resolve(orders, labels)
	want := []struct{ tag, source, closes string }{
		{"T-ARB-9", "label", ""}, {"F-SOL-2", "tool", "77"}, {"F-SOL-2", "parent", "77"}, {"F-SOL-2", "parent", "77"},
		{"TARB4", "okx", ""}, {"T-UNI-2", "label", "55"}, {"G-ETH", "tool", ""}, {"G-ETH", "parent", ""},
	}
	for i, w := range want {
		if got[i].EffectiveTag != w.tag || got[i].TagSource != w.source || got[i].ClosesSale != w.closes {
			t.Errorf("%d: %+v", i, got[i])
		}
	}
}

func fill(bill, order, inst, side, px, sz, fee, ccy string, ts int64) datastore.JournalFill {
	typ := okx.InstSpot
	if len(inst) > 5 && inst[len(inst)-5:] == "-SWAP" {
		typ = okx.InstSwap
	}
	return datastore.JournalFill{BillID: bill, OrderID: order, Instrument: inst, InstType: typ, Side: side, Price: px, Size: sz, Fee: fee, FeeCcy: ccy, TsMS: ts}
}

func TestStrategyPnL(t *testing.T) {
	ms := now.UnixMilli()
	entries := Resolve([]datastore.JournalOrder{
		{Kind: "order", OrderID: "s1", Instrument: "ARB-USDT", InstType: okx.InstSpot, Side: "sell", Tag: "T-ARB-1", State: "filled"},
		{Kind: "order", OrderID: "b1", Instrument: "ARB-USDT", InstType: okx.InstSpot, Side: "buy", Closes: "s1", State: "filled"},
		{Kind: "order", OrderID: "s2", Instrument: "ARB-USDT", InstType: okx.InstSpot, Side: "sell", Tag: "T-ARB-2", State: "filled"},
		{Kind: "order", OrderID: "b2", Instrument: "ARB-USDT", InstType: okx.InstSpot, Side: "buy", Tag: "T-ARB-2", Closes: "s2",
			State: "live", Size: "10", Filled: "2", Price: "0.45", SizeUnit: "base"},
		{Kind: "order", OrderID: "s3", Instrument: "UNI-USDT", InstType: okx.InstSpot, Side: "sell", Tag: "T-UNI-1", State: "filled"},
		{Kind: "order", OrderID: "f1", Instrument: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", Tag: "F-SOL-1", State: "filled"},
		{Kind: "order", OrderID: "f2", Instrument: "SOL-USDT", InstType: okx.InstSpot, Side: "sell", Tag: "F-SOL-1", State: "filled"},
		{Kind: "order", OrderID: "w1", Instrument: "ETH-USDT-SWAP", InstType: okx.InstSwap, Side: "sell", Tag: "G-ETH", State: "filled"},
	}, nil)
	fills := []datastore.JournalFill{
		// T: sell 10 ARB at 0.50 (fee 0.005 USDT), buy back 10.19 at 0.49 (fee 0.01019 ARB).
		fill("1", "s1", "ARB-USDT", "sell", "0.5", "10", "-0.005", "USDT", ms),
		fill("2", "b1", "ARB-USDT", "buy", "0.49", "6", "-0.006", "ARB", ms+1),
		fill("3", "b1", "ARB-USDT", "buy", "0.49", "4.19", "-0.00419", "ARB", ms+2),
		// T: a sale partly bought back while its buy is still open.
		fill("4", "s2", "ARB-USDT", "sell", "0.5", "10", "-0.005", "USDT", ms+3),
		fill("5", "b2", "ARB-USDT", "buy", "0.45", "2", "-0.002", "ARB", ms+4),
		// T: a sale no buy closes yet.
		fill("6", "s3", "UNI-USDT", "sell", "6", "1", "-0.006", "USDT", ms+5),
		// F: average cost, bought 2 SOL at 100 and sold what was received at 110.
		fill("7", "f1", "SOL-USDT", "buy", "100", "2", "-0.002", "SOL", ms+6),
		fill("8", "f2", "SOL-USDT", "sell", "110", "1.998", "-0.21978", "USDT", ms+7),
		// G: a swap closing fill.
		{BillID: "9", OrderID: "w1", Instrument: "ETH-USDT-SWAP", InstType: okx.InstSwap, Side: "sell", Price: "3000", Size: "1", Fee: "-0.1", FeeCcy: "USDT", PnL: "5", TsMS: ms + 8},
	}
	got := StrategyPnL(entries, fills, nil, PnLOptions{Detail: true})
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	f, g, tr := got[0], got[1], got[2]
	if f.Strategy != "F" || f.RealizedUSDT != "19.56022" || f.RoundTrips != 1 || f.FeesUSDT != "0.41978" {
		t.Errorf("F: %+v", f)
	}
	if g.Strategy != "G" || g.RealizedUSDT != "4.9" || g.RoundTrips != 1 || g.FeesUSDT != "0.1" {
		t.Errorf("G: %+v", g)
	}
	// tiers.py: net 4.995, spent 4.9931, received 10.17981, gained 0.17981,
	// realized 0.17981 x 0.49 + (4.995 - 4.9931) = 0.0900069.
	if tr.Strategy != "T" || tr.RealizedUSDT != "0.0900069" || tr.RoundTrips != 1 || tr.CoinsGained["ARB"] != "0.17981" {
		t.Errorf("T: %+v", tr)
	}
	if len(tr.Trips) != 1 || tr.Trips[0].Received != "10.17981" || len(tr.Trips[0].BuyOrderIDs) != 1 {
		t.Errorf("trip: %+v", tr.Trips)
	}
	open := tr.Open
	if open.OpenOrders != 1 || open.OpenBuyValue != "3.6" || len(open.AwaitingBuyBack) != 2 {
		t.Fatalf("open: %+v", open)
	}
	if a := open.AwaitingBuyBack[0]; !a.Linked || a.SaleOrderID != "s2" || a.BoughtBack != "2" {
		t.Errorf("linked: %+v", a)
	}
	if a := open.AwaitingBuyBack[1]; a.Linked || a.Instrument != "UNI-USDT" || a.NetProceeds != "5.994" || len(tr.Notes) != 1 {
		t.Errorf("unlinked: %+v %v", a, tr.Notes)
	}
	// The window keeps trips closed inside it; the strategy filter keeps one.
	if got := StrategyPnL(entries, fills, nil, PnLOptions{From: ms + 3, Strategy: "t"}); len(got) != 1 || got[0].RoundTrips != 0 || got[0].RealizedUSDT != "0" {
		t.Errorf("window: %+v", got)
	}
}

// A label links a buy-back after the fact, and tags an order unknown to the journal.
func TestLabelsPairTrips(t *testing.T) {
	ms := now.UnixMilli()
	fills := []datastore.JournalFill{
		fill("1", "100", "XLM-USDT", "sell", "0.2", "50", "-0.01", "USDT", ms),
		fill("2", "101", "XLM-USDT", "buy", "0.196", "50.9", "-0.0509", "XLM", ms+1),
	}
	labels := map[string]datastore.Label{"100": {OrderID: "100", Tag: "T-XLM-1"}, "101": {OrderID: "101", Tag: "T-XLM-1", Closes: "100"}}
	got := StrategyPnL(nil, fills, labels, PnLOptions{})
	if len(got) != 1 || got[0].Strategy != "T" || got[0].RoundTrips != 1 || got[0].CoinsGained["XLM"] != "0.8491" {
		t.Fatalf("%+v", got)
	}
}

type fakeOKX struct {
	pending  []okx.Order
	algos    map[string][]okx.AlgoOrder
	history  map[string][]okx.Order
	fills    map[string][]okx.Fill
	details  map[string]okx.Order
	requests []string
}

func (f *fakeOKX) PendingOrders(_ context.Context, after string) ([]okx.Order, error) {
	f.requests = append(f.requests, "pending")
	return f.pending, nil
}

func (f *fakeOKX) PendingAlgoOrders(_ context.Context, kind, _ string) ([]okx.AlgoOrder, error) {
	f.requests = append(f.requests, "algo "+kind)
	return f.algos[kind], nil
}

func (f *fakeOKX) OrderHistory(_ context.Context, q okx.OrderHistoryQuery) ([]okx.Order, error) {
	f.requests = append(f.requests, "history "+q.InstType+" "+strconv.FormatBool(!q.Begin.IsZero()))
	return f.history[q.InstType], nil
}

func (f *fakeOKX) OrderDetails(_ context.Context, _, ordID, clOrdID string) (okx.Order, error) {
	f.requests = append(f.requests, "details "+ordID+clOrdID)
	if o, ok := f.details[ordID+clOrdID]; ok {
		return o, nil
	}
	return okx.Order{}, &okx.APIError{Code: "51603"}
}

// Fills pages by bill ID: two per page in this fake.
func (f *fakeOKX) Fills(_ context.Context, q okx.FillQuery) ([]okx.Fill, error) {
	f.requests = append(f.requests, "fills "+q.InstType+" "+q.After)
	list := f.fills[q.InstType]
	start := 0
	if q.After != "" {
		for i, x := range list {
			if x.BillID == q.After {
				start = i + 1
			}
		}
	}
	return list[start:], nil
}

func TestSync(t *testing.T) {
	st := store(t)
	ms := now.UnixMilli()
	// An intent written by a tool, acknowledged later.
	if _, err := st.RecordOrder(ctx, "acct", datastore.JournalOrder{Kind: "order", ClientID: "mcpA", Instrument: "ARB-USDT", InstType: okx.InstSpot,
		Tool: "place_order", Tag: "T-ARB-1", State: "pending", CreatedMS: ms - 60_000, UpdatedMS: ms - 60_000}, "intent", ""); err != nil {
		t.Fatal(err)
	}
	// An intent OKX never received, and an algo order no longer pending.
	if _, err := st.RecordOrder(ctx, "acct", datastore.JournalOrder{Kind: "order", ClientID: "mcpB", Instrument: "ARB-USDT", InstType: okx.InstSpot,
		State: "pending", CreatedMS: ms - 600_000, UpdatedMS: ms - 600_000}, "intent", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RecordOrder(ctx, "acct", datastore.JournalOrder{Kind: "algo", OrderID: "A1", ClientID: "mcpC", Instrument: "SOL-USDT",
		Tag: "F-SOL-1", State: "live", CreatedMS: ms - 600_000, UpdatedMS: ms - 600_000}, "intent", ""); err != nil {
		t.Fatal(err)
	}
	ex := &fakeOKX{
		pending: []okx.Order{{OrdID: "11", ClOrdID: "mcpA", InstID: "ARB-USDT", InstType: okx.InstSpot, Side: "sell", State: "live", Sz: "10", Px: "0.5", Tag: "TARB1", CTime: okx.Text(strconv.FormatInt(ms-59_000, 10))}},
		history: map[string][]okx.Order{okx.InstSpot: {
			{OrdID: "12", ClOrdID: "mcpD", InstID: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", State: "filled", AccFillSz: "1", AvgPx: "100", AlgoID: "A1", CTime: okx.Text(strconv.FormatInt(ms-1000, 10))},
		}},
		fills: map[string][]okx.Fill{okx.InstSpot: {
			{BillID: "b3", OrdID: "12", InstID: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", FillPx: "100", FillSz: "1", Fee: "-0.001", FeeCcy: "SOL", Ts: okx.Text(strconv.FormatInt(ms-500, 10))},
			{BillID: "b2", OrdID: "9", InstID: "ARB-USDT", InstType: okx.InstSpot, Side: "sell", FillPx: "0.5", FillSz: "1", Fee: "-0.0005", FeeCcy: "USDT", Ts: okx.Text(strconv.FormatInt(ms-800, 10))},
		}},
	}
	dir := t.TempDir()
	ledger := filepath.Join(dir, "closes.jsonl")
	if err := os.WriteFile(ledger, []byte(`{"sale_order_id":"9","client_order_id":"mcpD","kind":"order"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	closes, err := ReadClosesLedger(ledger)
	if err != nil || closes["mcpD"] != "9" {
		t.Fatal(closes, err)
	}
	report, err := Sync(ctx, st, ex, SyncOptions{Account: "acct", Closes: closes, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	if report.OrdersAdded != 1 || report.FillsAdded != 2 || len(report.Unresolved) != 0 || report.Truncated {
		t.Fatalf("%+v", report)
	}
	views, total, err := Select(ctx, st, "acct", Filter{}, true)
	if err != nil || total != 4 {
		t.Fatal(views, total, err)
	}
	byClient := map[string]OrderView{}
	for _, v := range views {
		byClient[v.ClientOrderID] = v
	}
	if a := byClient["mcpA"]; a.OrderID != "11" || a.State != "live" || a.Tag != "T-ARB-1" || a.OKXTag != "TARB1" || a.Tool != "place_order" {
		t.Errorf("acknowledged: %+v", a)
	}
	if b := byClient["mcpB"]; b.State != "not_placed" {
		t.Errorf("never received: %+v", b)
	}
	if c := byClient["mcpC"]; c.State != "triggered" {
		t.Errorf("algo: %+v", c)
	}
	if d := byClient["mcpD"]; d.Tag != "F-SOL-1" || d.TagSource != "parent" || d.Closes != "9" || len(d.Fills) != 1 {
		t.Errorf("child: %+v", d)
	}
	// A second sync reads the new pages only and stops at a known fill.
	ex.requests = nil
	ex.fills[okx.InstSpot] = append([]okx.Fill{{BillID: "b4", OrdID: "11", InstID: "ARB-USDT", InstType: okx.InstSpot, Side: "sell", FillPx: "0.5", FillSz: "10", Fee: "-0.005", FeeCcy: "USDT", Ts: okx.Text(strconv.FormatInt(ms, 10))}}, ex.fills[okx.InstSpot]...)
	report, err = Sync(ctx, st, ex, SyncOptions{Account: "acct", Now: func() time.Time { return now.Add(time.Minute) }})
	if err != nil || report.FillsAdded != 1 || report.OrdersAdded != 0 {
		t.Fatal(report, err)
	}
	for _, r := range ex.requests {
		if r == "history SPOT false" {
			t.Errorf("the second history read must start from the cursor: %v", ex.requests)
		}
	}
	if list, _, _ := Select(ctx, st, "acct", Filter{Strategy: "t", State: "open"}, false); len(list) != 1 || list[0].OrderID != "11" {
		t.Errorf("filter: %+v", list)
	}
}

func TestSyncResumesTruncatedFills(t *testing.T) {
	st := store(t)
	var list []okx.Fill
	for i := 9; i >= 0; i-- {
		list = append(list, okx.Fill{BillID: "b" + strconv.Itoa(i), OrdID: "1", InstID: "ARB-USDT", InstType: okx.InstSpot, Side: "buy", FillPx: "1", FillSz: "1", Ts: okx.Text(strconv.FormatInt(now.UnixMilli()-int64(i), 10))})
	}
	ex := &pagedFills{list: list}
	for round, want := range []int{4, 4, 2, 0} {
		report, err := Sync(ctx, st, ex, SyncOptions{Account: "acct", Now: func() time.Time { return now }, MaxPages: 2, pageSize: 2})
		if err != nil || report.FillsAdded != want {
			t.Fatalf("round %d: %+v %v", round, report, err)
		}
	}
}

// pagedFills serves two fills per page.
type pagedFills struct {
	fakeOKX
	list []okx.Fill
}

func (p *pagedFills) Fills(_ context.Context, q okx.FillQuery) ([]okx.Fill, error) {
	if q.InstType != okx.InstSpot {
		return nil, nil
	}
	start := 0
	for i, x := range p.list {
		if x.BillID == q.After {
			start = i + 1
		}
	}
	end := min(start+2, len(p.list))
	return p.list[start:end], nil
}

// B11: an OCO keeps its take-profit next to its stop, and an order keeps
// its attached TP/SL.
func TestSyncKeepsBothLegs(t *testing.T) {
	st := store(t)
	ms := strconv.FormatInt(now.UnixMilli()-60_000, 10)
	ex := &fakeOKX{
		pending: []okx.Order{{OrdID: "31", InstID: "ETH-USDT", InstType: okx.InstSpot, Side: "buy", State: "live", Sz: "0.01", Px: "2900", CTime: okx.Text(ms),
			AttachAlgoOrds: []okx.AttachedAlgo{{TpTriggerPx: "3600", TpOrdPx: "-1", SlTriggerPx: "2700", SlOrdPx: "2690"}}}},
		algos: map[string][]okx.AlgoOrder{"conditional,oco": {{AlgoID: "A9", InstID: "FIL-USDT", InstType: okx.InstSpot, OrdType: "oco", Side: "sell", Sz: "10",
			State: "live", TpTriggerPx: "1.9", TpOrdPx: "-1", SlTriggerPx: "1.2", SlOrdPx: "-1", CTime: okx.Text(ms)}}},
	}
	if _, err := Sync(ctx, st, ex, SyncOptions{Account: "acct", Now: func() time.Time { return now }}); err != nil {
		t.Fatal(err)
	}
	views, _, err := Select(ctx, st, "acct", Filter{}, false)
	if err != nil || len(views) != 2 {
		t.Fatal(views, err)
	}
	byID := map[string]OrderView{}
	for _, v := range views {
		byID[v.OrderID] = v
	}
	if v := byID["A9"]; v.TakeProfit != "1.9" || v.TakeProfitPx != "-1" || v.StopLoss != "1.2" || v.StopLossPx != "-1" || v.TriggerPrice != "1.2" {
		t.Errorf("OCO: %+v", v)
	}
	if v := byID["31"]; v.TakeProfit != "3600" || v.StopLoss != "2700" || v.StopLossPx != "2690" || v.TriggerPrice != "" {
		t.Errorf("attached TP/SL: %+v", v)
	}
	// A take-profit moved on OKX is a difference; an attached one is not compared.
	algo := datastore.JournalOrder{Kind: "algo", TPTrigger: "1.9", SLTrigger: "1.2"}
	if d := diff(algo, datastore.JournalOrder{Kind: "algo", TPTrigger: "2.0", SLTrigger: "1.2"}); len(d) != 1 || d[0] != (FieldDiff{"take_profit_trigger", "1.9", "2.0"}) {
		t.Errorf("algo diff: %+v", d)
	}
	if d := diff(datastore.JournalOrder{Kind: "order", TPTrigger: "3600"}, datastore.JournalOrder{Kind: "order"}); len(d) != 0 {
		t.Errorf("attached diff: %+v", d)
	}
	if _, err := ParseExpected([]Expected{{OrderID: "A9", Kind: "algo", Instrument: "FIL-USDT", TakeProfit: "1,9"}}); err == nil {
		t.Error("a malformed take_profit_trigger must be refused")
	}
}
