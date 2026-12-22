package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"okx-mcp/internal/journal"
	"okx-mcp/internal/localdata"
	"okx-mcp/internal/okx"
)

// journalAccountFake answers the read requests of a journal sync.
type journalAccountFake struct {
	perm    string
	pending []okx.Order
	history []okx.Order
	fills   []okx.Fill
	calls   int
}

func (f *journalAccountFake) AccountConfig(context.Context) (okx.AccountConfig, error) {
	f.calls++
	return okx.AccountConfig{UID: "42", Perm: f.perm}, nil
}

func (f *journalAccountFake) PendingOrders(context.Context, string) ([]okx.Order, error) {
	f.calls++
	return f.pending, nil
}

func (f *journalAccountFake) PendingAlgoOrders(context.Context, string, string) ([]okx.AlgoOrder, error) {
	f.calls++
	return nil, nil
}

func (f *journalAccountFake) OrderHistory(_ context.Context, q okx.OrderHistoryQuery) ([]okx.Order, error) {
	f.calls++
	if q.InstType != okx.InstSpot {
		return nil, nil
	}
	return f.history, nil
}

func (f *journalAccountFake) OrderDetails(context.Context, string, string, string) (okx.Order, error) {
	f.calls++
	return okx.Order{}, &okx.APIError{Code: "51603"}
}

func (f *journalAccountFake) Fills(_ context.Context, q okx.FillQuery) ([]okx.Fill, error) {
	f.calls++
	if q.InstType != okx.InstSpot || q.After != "" {
		return nil, nil
	}
	return f.fills, nil
}

func TestJournalCommand(t *testing.T) {
	isolateStore(t)
	t.Setenv(localdata.ConfigEnv, t.TempDir())
	fake := &journalAccountFake{perm: "read_only",
		history: []okx.Order{
			{OrdID: "700", InstID: "ADA-USDT", InstType: okx.InstSpot, Side: "sell", State: "filled", Sz: "100", AccFillSz: "100", AvgPx: "1", CTime: "1797800000000"},
			{OrdID: "701", InstID: "ADA-USDT", InstType: okx.InstSpot, Side: "buy", State: "filled", Sz: "101.9", AccFillSz: "101.9", AvgPx: "0.98", CTime: "1797810000000"},
		},
		fills: []okx.Fill{
			{BillID: "2", OrdID: "701", InstID: "ADA-USDT", InstType: okx.InstSpot, Side: "buy", FillPx: "0.98", FillSz: "101.9", Fee: "-0.1019", FeeCcy: "ADA", Ts: "1797810000000"},
			{BillID: "1", OrdID: "700", InstID: "ADA-USDT", InstType: okx.InstSpot, Side: "sell", FillPx: "1", FillSz: "100", Fee: "-0.1", FeeCcy: "USDT", Ts: "1797800000000"},
		}}
	old := journalClient
	journalClient = func(string, bool) (journalReader, error) { return fake, nil }
	t.Cleanup(func() { journalClient = old })

	// Offline needs a journal to read.
	if code, out := cliOutput(t, "journal", "show", "-offline"); code != 1 || !strings.Contains(out, "no live data store") {
		t.Fatal(code, out)
	}
	labels := filepath.Join(t.TempDir(), "labels.jsonl")
	for _, bad := range []string{`{"order_id":"x1","tag":"T-ADA-1"}`, `{"order_id":"700","tag":"T ADA"}`, `{"order_id":"700","closes":"700"}`,
		`{"order_id":"700","tag":"T-ADA-1","extra":1}`, "{\"order_id\":\"700\"}\n{\"order_id\":\"700\"}", ""} {
		if err := os.WriteFile(labels, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if code, out := cliOutput(t, "journal", "label", "-file", labels); code == 0 {
			t.Errorf("accepted %q: %s", bad, out)
		}
	}
	if err := os.WriteFile(labels, []byte(`{"order_id":"700","tag":"T-ADA-1"}`+"\n"+`{"order_id":"701","tag":"T-ADA-1","closes":"700","note":"before P3"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out := cliOutput(t, "journal", "label", "-file", labels)
	if r := decode[labelReport](t, out); code != 0 || r.Labels != 2 || r.Known != 0 || len(r.Unknown) != 2 {
		t.Fatal(code, out)
	}
	if code, out = cliOutput(t, "journal", "sync"); code != 0 || decode[journal.SyncReport](t, out).FillsAdded != 2 {
		t.Fatal(code, out)
	}
	before := fake.calls
	code, out = cliOutput(t, "journal", "pnl", "-offline", "-detail")
	pnl := decode[struct {
		Strategies []journal.StrategyResult `json:"strategies"`
	}](t, out)
	// Net 99.9, spent 99.862, received 101.7981: gained 1.7981 x 0.98 + 0.038 left.
	if code != 0 || fake.calls != before || len(pnl.Strategies) != 1 || pnl.Strategies[0].RealizedUSDT != "1.800138" || pnl.Strategies[0].CoinsGained["ADA"] != "1.7981" {
		t.Fatal(code, out)
	}
	code, out = cliOutput(t, "journal", "show", "-strategy", "T", "-detail")
	show := decode[struct {
		Total  int                 `json:"total"`
		Orders []journal.OrderView `json:"orders"`
	}](t, out)
	if code != 0 || show.Total != 2 || show.Orders[0].Closes != "700" || show.Orders[0].TagSource != "label" || len(show.Orders[0].Fills) != 1 {
		t.Fatal(code, out)
	}
	// A key with Withdraw permission is refused before any read.
	fake.perm = "read_only,withdraw"
	if code, out := cliOutput(t, "journal", "sync"); code != 1 || !strings.Contains(out, "refusing to read account data") {
		t.Fatal(code, out)
	}
	journalClient = func(string, bool) (journalReader, error) { return nil, errors.New("no key in tests") }
	if code, out := cliOutput(t, "journal", "pnl", "-offline", "-strategy", "T"); code != 0 || !strings.Contains(out, `"realized_usdt": "1.800138"`) {
		t.Fatal(code, out)
	}
	for _, bad := range [][]string{{"journal", "drop"}, {"journal", "sync", "-offline"}, {"journal", "show", "-file", labels}, {"journal", "label"},
		{"journal", "show", "-limit", "0"}, {"journal", "show", "-since", "2026-12-21", "-until", "2026-12-20"}} {
		if code, out := cliOutput(t, bad...); code == 0 {
			t.Errorf("accepted %v: %s", bad, out)
		}
	}
}

func TestReconcileCommand(t *testing.T) {
	isolateStore(t)
	t.Setenv(localdata.ConfigEnv, t.TempDir())
	fake := &journalAccountFake{perm: "read_only", pending: []okx.Order{
		{OrdID: "800", InstID: "ADA-USDT", InstType: okx.InstSpot, Side: "sell", OrdType: "limit", State: "live", Px: "1.2", Sz: "50", AccFillSz: "0", CTime: "1797800000000"},
		{OrdID: "801", InstID: "ADA-USDT", InstType: okx.InstSpot, Side: "buy", OrdType: "limit", State: "live", Px: "0.9", Sz: "50", AccFillSz: "0", CTime: "1797800000000"},
	}}
	old := journalClient
	journalClient = func(string, bool) (journalReader, error) { return fake, nil }
	t.Cleanup(func() { journalClient = old })
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	// The order left out of the expected list is flagged, and the exit code says so.
	partial := write("partial.json", `[{"order_id":"800","instrument":"ADA-USDT","side":"sell","price":"1.2","size":"50","tag":"T-ADA-1"}]`)
	code, out := cliOutput(t, "reconcile", "-file", partial)
	r := decode[journal.ReconcileReport](t, out[:strings.LastIndex(out, "}")+1])
	if code != 1 || r.InSync || len(r.Unexpected) != 1 || r.Unexpected[0].OrderID != "801" || !strings.Contains(out, "open orders differ") {
		t.Fatal(code, out)
	}
	full := write("full.jsonl", `{"order_id":"800","instrument":"ADA-USDT"}`+"\n\n"+`{"order_id":"801","instrument":"ADA-USDT","price":"0.90"}`+"\n")
	if code, out := cliOutput(t, "reconcile", "-file", full); code != 0 || !strings.Contains(out, `"in_sync": true`) {
		t.Fatal(code, out)
	}
	// The journal starts empty: -fix-journal fills it, then it matches OKX.
	if code, out := cliOutput(t, "reconcile", "-fix-journal"); code != 1 || !strings.Contains(out, `"orders_added": 2`) {
		t.Fatal(code, out)
	}
	if code, out := cliOutput(t, "reconcile"); code != 0 || !strings.Contains(out, `"matched": 2`) {
		t.Fatal(code, out)
	}
	bad := write("bad.json", `[{"order_id":"800","instrument":"ADA-USDT","qty":"1"}]`)
	for _, args := range [][]string{{"reconcile", "extra"}, {"reconcile", "-file", bad}, {"reconcile", "-fills-since", "yesterday"}} {
		if code, out := cliOutput(t, args...); code == 0 {
			t.Errorf("accepted %v: %s", args, out)
		}
	}
}
