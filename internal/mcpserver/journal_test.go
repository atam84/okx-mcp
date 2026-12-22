package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/okx"
)

func journalRows(t *testing.T) []datastore.JournalOrder {
	t.Helper()
	rows, err := openStore(t, false).JournalOrders(context.Background(), journal.Account(false, "1"), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestOrdersAreJournaled(t *testing.T) {
	isolateData(t)
	ex, do := tradingSession(t, newFake().tradeKey(), Options{})
	r, errText := do("place_order", map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit",
		"size": "0.001", "price": "95000", "tag": "F-BTC-2026-12-21-long"})
	if errText != "" {
		t.Fatal(errText)
	}
	// OKX receives the compact tag, cut to 16 letters and digits.
	if ex.placed[0].Tag != "FBTC20261221long" || r.Tag != "F-BTC-2026-12-21-long" {
		t.Fatalf("request %+v result %+v", ex.placed[0], r)
	}
	if _, errText := do("place_order", map[string]any{"instrument": "BTC-USDT", "side": "sell", "order_type": "limit", "size": "0.001",
		"price": "99000", "tag": "T BTC"}); !strings.Contains(errText, "tag must be") || len(ex.placed) != 1 {
		t.Fatalf("invalid tag: %s", errText)
	}
	rows := journalRows(t)
	if len(rows) != 1 {
		t.Fatalf("%+v", rows)
	}
	o := rows[0]
	if o.Kind != "order" || o.OrderID != "91" || o.ClientID != ex.placed[0].ClOrdID || o.State != "live" || o.Tool != "place_order" ||
		o.Tag != "F-BTC-2026-12-21-long" || o.OKXTag != "FBTC20261221long" || o.Reason != "fixture" || !strings.Contains(o.Plan, `"invalidation_price":"94000"`) ||
		o.Side != "buy" || o.Price != "95000" || o.Size != "0.001" || o.InstType != okx.InstSpot {
		t.Fatalf("%+v", o)
	}
	if _, errText := do("cancel_order", map[string]any{"instrument": "BTC-USDT", "order_id": "91"}); errText != "" {
		t.Fatal(errText)
	}
	events, _ := openStore(t, false).JournalEvents(context.Background(), o.ID)
	if len(events) != 3 || events[0].Event != "intent" || events[1].Event != "accepted" || events[2].Event != "cancel" {
		t.Fatalf("%+v", events)
	}
	// A batch, a trigger order and a trailing stop carry their tags too.
	cs := connect(t, ex, Options{Trading: true})
	batch, errText := call[BatchResult](t, cs, "place_batch_orders", map[string]any{"orders": []map[string]any{
		{"instrument": "BTC-USDT", "side": "sell", "order_type": "limit", "size": "0.001", "price": "101000", "tag": "T-BTC-1"},
		{"instrument": "BTC-USDT", "side": "sell", "order_type": "limit", "size": "0.001", "price": "102000", "tag": "T-BTC-2"},
	}})
	if errText != "" || batch.Results[0].Tag != "T-BTC-1" {
		t.Fatalf("%+v %s", batch, errText)
	}
	if _, errText := do("place_trailing_stop", map[string]any{"instrument": "BTC-USDT", "size": "0.001", "callback_ratio": "0.02", "tag": "G-BTC"}); errText != "" {
		t.Fatal(errText)
	}
	if ex.algoPlaced[0].Tag != "GBTC" {
		t.Fatalf("%+v", ex.algoPlaced[0])
	}
	list, errText := call[JournalResult](t, cs, "get_order_journal", map[string]any{"offline": true, "strategy": "T"})
	if errText != "" || list.Total != 2 || list.Sync != nil || list.Orders[0].Tag != "T-BTC-2" || list.Orders[0].Strategy != "T" {
		t.Fatalf("%+v %s", list, errText)
	}
	planned, errText := call[JournalResult](t, cs, "get_order_journal", map[string]any{"offline": true, "tag": "F-*"})
	if errText != "" || planned.Total != 1 || planned.Orders[0].Reason != "fixture" || planned.Orders[0].Plan["budget_usdt"] != "5" {
		t.Fatalf("%+v %s", planned, errText)
	}
	algo, _ := call[JournalResult](t, cs, "get_order_journal", map[string]any{"offline": true, "tag": "G-*", "detail": true})
	if algo.Total != 1 || algo.Orders[0].Kind != "algo" || algo.Orders[0].OrderID != "77" || len(algo.Orders[0].Events) != 2 {
		t.Fatalf("%+v", algo)
	}
}

// A journal that cannot record holds back orders that add risk only.
func TestJournalUnavailable(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(datastore.Env, filepath.Join(blocker, "data"))
	dir := t.TempDir()
	ex, do := tradingSession(t, newFake().tradeKey(), Options{RiskDir: dir})
	_, errText := do("place_order", map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "95000"})
	if !strings.Contains(errText, "order journal unavailable, nothing was sent") || len(ex.placed) != 0 {
		t.Fatalf("%s %+v", errText, ex.placed)
	}
	refusals, _ := os.ReadFile(filepath.Join(dir, "refusals.jsonl"))
	if !strings.Contains(string(refusals), `"reason":"journal"`) {
		t.Fatalf("refusal log: %s", refusals)
	}
	// A cash sale only reduces: it goes through with a note and a trace.
	r, errText := do("place_order", map[string]any{"instrument": "BTC-USDT", "side": "sell", "order_type": "limit", "size": "0.001", "price": "99000", "tag": "T-BTC-1"})
	if errText != "" || len(ex.placed) != 1 || !strings.Contains(strings.Join(r.Notes, " "), "order journal could not record") {
		t.Fatalf("%+v %s", r, errText)
	}
	if _, errText := do("place_trailing_stop", map[string]any{"instrument": "BTC-USDT", "size": "0.001", "callback_ratio": "0.02"}); errText != "" {
		t.Fatal(errText)
	}
	if _, errText := do("cancel_order", map[string]any{"instrument": "BTC-USDT", "order_id": "91"}); errText != "" {
		t.Fatal(errText)
	}
	trace, _ := os.ReadFile(filepath.Join(dir, "journal-errors.jsonl"))
	if strings.Count(string(trace), "\n") != 3 {
		t.Fatalf("journal errors: %s", trace)
	}
}

func TestStrategyPnLSyncsFromOKX(t *testing.T) {
	isolateData(t)
	dir := t.TempDir()
	ex := newFake()
	ex.history = []okx.Order{
		{OrdID: "500", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "sell", State: "filled", Sz: "0.01", AccFillSz: "0.01", AvgPx: "100000", CTime: "1793400000000"},
		{OrdID: "501", ClOrdID: "mcpX", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "buy", State: "filled", Sz: "0.0102", AccFillSz: "0.0102", AvgPx: "97000", CTime: "1793410000000"},
	}
	ex.fills = func(q okx.FillQuery) []okx.Fill {
		if q.InstType != okx.InstSpot || q.After != "" {
			return nil
		}
		return []okx.Fill{
			{BillID: "2", OrdID: "501", ClOrdID: "mcpX", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "buy", FillPx: "97000", FillSz: "0.0102", Fee: "-0.0000102", FeeCcy: "BTC", Ts: "1793410000000"},
			{BillID: "1", OrdID: "500", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "sell", FillPx: "100000", FillSz: "0.01", Fee: "-1", FeeCcy: "USDT", Ts: "1793400000000"},
		}
	}
	// The S02 ledger links the buy to its sale; a label tags the sale.
	ledger := journal.ClosesLedger(dir, false, "1")
	if err := os.MkdirAll(filepath.Dir(ledger), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledger, []byte(`{"sale_order_id":"500","client_order_id":"mcpX","kind":"order"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	st, err := datastore.Open(context.Background(), "", false, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutLabels(context.Background(), journal.Account(false, "1"), []datastore.Label{{OrderID: "500", Tag: "T-BTC-1"}}); err != nil {
		t.Fatal(err)
	}
	st.Close()
	cs := connect(t, ex, Options{RiskDir: dir})
	r, errText := call[StrategyPnLResult](t, cs, "get_strategy_pnl", map[string]any{"detail": true})
	if errText != "" || r.Sync == nil || r.Sync.FillsAdded != 2 || r.Sync.OrdersAdded != 2 || len(r.Strategies) != 1 {
		t.Fatalf("%+v %s", r, errText)
	}
	// Net 999, spent 989.4, received 0.0101898: gained 0.0001898 x 97000 + 9.6 left.
	s := r.Strategies[0]
	if s.Strategy != "T" || s.RealizedUSDT != "28.0106" || s.RoundTrips != 1 || s.CoinsGained["BTC"] != "0.0001898" || len(s.Trips) != 1 {
		t.Fatalf("%+v", s)
	}
	j, _ := call[JournalResult](t, cs, "get_order_journal", map[string]any{"offline": true, "detail": true})
	if j.Total != 2 || j.Orders[0].Closes != "500" || j.Orders[0].Tag != "" || len(j.Orders[0].Fills) != 1 || j.Labels == "" {
		t.Fatalf("%+v", j)
	}
	// Offline reads the stored journal without asking OKX.
	before := ex.callCount("Fills")
	if r, _ := call[StrategyPnLResult](t, cs, "get_strategy_pnl", map[string]any{"offline": true}); r.Sync != nil || ex.callCount("Fills") != before || r.Strategies[0].RealizedUSDT != "28.0106" {
		t.Fatalf("%+v", r)
	}
	// The read-only server never sends anything.
	if ex.writes() != 0 {
		t.Fatal("journal tools must not write to OKX")
	}
}

func TestReconcileOrders(t *testing.T) {
	isolateData(t)
	ex := newFake()
	ex.orders = []okx.Order{
		{OrdID: "700", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "sell", OrdType: "limit", State: "live", Px: "101000", Sz: "0.001", AccFillSz: "0", CTime: "1793400000000"},
		{OrdID: "701", InstID: "ETH-USDT", InstType: okx.InstSpot, Side: "buy", OrdType: "limit", State: "live", Px: "3000", Sz: "0.01", AccFillSz: "0", CTime: "1793400000000"},
	}
	cs := connect(t, ex, Options{})
	// A list that lacks one open order flags it.
	r, errText := call[ReconcileResult](t, cs, "reconcile_orders", map[string]any{"expected": []map[string]any{
		{"order_id": "700", "instrument": "BTC-USDT", "price": "101000", "size": "0.001", "tag": "T-BTC-1"}}})
	if errText != "" || r.InSync || r.Source != "list" || r.Matched != 1 || len(r.Unexpected) != 1 || r.Unexpected[0].OrderID != "701" || r.JournalFix != nil {
		t.Fatalf("%+v %s", r, errText)
	}
	if _, errText := call[ReconcileResult](t, cs, "reconcile_orders", map[string]any{"expected": []map[string]any{{"instrument": "BTC-USDT"}}}); !strings.Contains(errText, "order_id or client_order_id") {
		t.Fatalf("invalid list: %s", errText)
	}
	// An empty journal expects nothing; fix_journal then reads OKX into it.
	r, errText = call[ReconcileResult](t, cs, "reconcile_orders", map[string]any{"fix_journal": true})
	if errText != "" || r.Source != "journal" || len(r.Unexpected) != 2 || len(r.Notes) == 0 || r.JournalFix == nil || r.JournalFix.OrdersAdded != 2 {
		t.Fatalf("%+v %s", r, errText)
	}
	if r, _ = call[ReconcileResult](t, cs, "reconcile_orders", nil); !r.InSync || r.Matched != 2 {
		t.Fatalf("after the fix: %+v", r)
	}
	// An order canceled on OKX goes missing with its final state.
	ex.orders = ex.orders[:1]
	ex.details = map[string]okx.Order{"701": {OrdID: "701", InstID: "ETH-USDT", State: "canceled", AccFillSz: "0"}}
	r, _ = call[ReconcileResult](t, cs, "reconcile_orders", nil)
	if r.InSync || len(r.Missing) != 1 || r.Missing[0].Expected.OrderID != "701" || r.Missing[0].OKXState != "canceled" {
		t.Fatalf("canceled: %+v", r)
	}
	if rows := journalRows(t); rows[0].State != "live" || rows[1].State != "live" {
		t.Fatalf("reconcile without fix_journal must not change the journal: %+v", rows)
	}
	if ex.writes() != 0 {
		t.Fatal("reconcile must not write to OKX")
	}
}

func TestJournalToolsHideAmounts(t *testing.T) {
	isolateData(t)
	ex := newFake()
	ex.orders = []okx.Order{{OrdID: "900", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "buy", OrdType: "limit", State: "partially_filled", Px: "95000", Sz: "0.002", AccFillSz: "0.001", CTime: "1793400000000"}}
	ex.history = []okx.Order{{OrdID: "901", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "buy", State: "filled", Sz: "0.01", AccFillSz: "0.01", AvgPx: "90000", CTime: "1793300000000"},
		{OrdID: "902", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "sell", State: "filled", Sz: "0.01", AccFillSz: "0.01", AvgPx: "100000", CTime: "1793310000000"}}
	ex.fills = func(q okx.FillQuery) []okx.Fill {
		if q.InstType != okx.InstSpot || q.After != "" {
			return nil
		}
		return []okx.Fill{
			{BillID: "12", OrdID: "902", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "sell", FillPx: "100000", FillSz: "0.01", Fee: "-1", FeeCcy: "USDT", Ts: "1793310000000"},
			{BillID: "11", OrdID: "901", InstID: "BTC-USDT", InstType: okx.InstSpot, Side: "buy", FillPx: "90000", FillSz: "0.01", Fee: "-0.9", FeeCcy: "USDT", Ts: "1793300000000"},
		}
	}
	cs := connect(t, ex, Options{HideAmounts: true})
	j, errText := call[JournalResult](t, cs, "get_order_journal", map[string]any{"detail": true})
	if errText != "" || !j.Hidden || j.Total != 3 {
		t.Fatalf("%+v %s", j, errText)
	}
	for _, o := range j.Orders {
		if o.Size != "" || o.Filled != "" || o.Fee != "" || o.Price == "" && o.AveragePrice == "" {
			t.Errorf("amounts shown: %+v", o)
		}
		for _, f := range o.Fills {
			if f.Size != "" || f.Fee != "" || f.Price == "" {
				t.Errorf("fill amounts shown: %+v", f)
			}
		}
	}
	p, _ := call[StrategyPnLResult](t, cs, "get_strategy_pnl", map[string]any{"offline": true})
	if !p.Hidden || len(p.Strategies) != 1 || p.Strategies[0].RealizedUSDT != "" || p.Strategies[0].FeesUSDT != "" || p.Strategies[0].Fills != 2 {
		t.Fatalf("%+v", p)
	}
	r, _ := call[ReconcileResult](t, cs, "reconcile_orders", map[string]any{"expected": []map[string]any{
		{"order_id": "900", "instrument": "BTC-USDT", "size": "0.003", "filled": "0.001"}}})
	if !r.Hidden || len(r.Differences) != 1 || r.Differences[0].Fields[0] != (journal.FieldDiff{Field: "size"}) || r.Differences[0].OKX.Size != "" || r.Differences[0].OKX.Price != "95000" {
		t.Fatalf("%+v", r)
	}
}

// B11: the journal keeps both legs of an OCO and the TP/SL attached to an
// order, not only the stop.
func TestJournalKeepsTakeProfit(t *testing.T) {
	isolateData(t)
	ex, do := tradingSession(t, withPositions(newFake().tradeKey()), Options{})
	if _, errText := do("place_tp_sl", map[string]any{"instrument": "ETH-USDT-SWAP", "take_profit_trigger_price": "2000", "stop_loss_trigger_price": "2600"}); errText != "" {
		t.Fatal(errText)
	}
	if _, errText := do("place_order", map[string]any{"plan": testPlan("94000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "limit",
		"size": "0.001", "price": "95000", "take_profit_trigger_price": "99000", "stop_loss_trigger_price": "94000"}); errText != "" {
		t.Fatal(errText)
	}
	if len(ex.algoPlaced) != 1 || len(ex.placed) != 1 {
		t.Fatalf("%+v %+v", ex.algoPlaced, ex.placed)
	}
	byKind := map[string]datastore.JournalOrder{}
	for _, r := range journalRows(t) {
		byKind[r.Kind] = r
	}
	if o := byKind["algo"]; o.OrdType != "oco" || o.TPTrigger != "2000" || o.TPPrice != "-1" || o.SLTrigger != "2600" || o.SLPrice != "-1" || o.TriggerPrice != "2600" {
		t.Errorf("OCO: %+v", o)
	}
	if o := byKind["order"]; o.TPTrigger != "99000" || o.SLTrigger != "94000" || o.AttachClientID == "" {
		t.Errorf("attached TP/SL: %+v", o)
	}
}
