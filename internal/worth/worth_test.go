package worth

import (
	"context"
	"math/big"
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

var ctx = context.Background()

func store(t *testing.T) *datastore.Store {
	t.Helper()
	s, err := datastore.Open(ctx, t.TempDir(), false, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// The okx-trading shape: other keys are ignored, numbers are JSON numbers.
const stateFile = `{
 "strategy_status": "ignored",
 "baseline": {"time": "2026-11-01T00:00:00Z", "holdings": {"OP": 100, "USDT": 50}, "prices": {"OP": 2.0}, "note": "start"},
 "deposits": [
  {"time": "2026-11-02T10:00:00Z", "amount": 100.0, "asset": "USDT", "qty": null},
  {"time": "2026-11-04T00:00:00Z", "amount": 90, "asset": "SOL", "qty": 1, "price_at_arrival": 90}
 ],
 "snapshots": [
  {"time": "2026-11-03T08:00:00Z", "holdings": {"OP": 100, "USDT": 150}, "prices": {"OP": 1.9}, "edge": 0},
  {"time": "2026-11-05T08:00:00Z", "holdings": {"OP": 100, "USDT": 100, "SOL": 1.5}, "prices": {"OP": 2.4, "SOL": 95}},
  {"time": "2026-11-05T20:00:00Z", "holdings": {"OP": 100, "USDT": 120, "SOL": 1.5}, "prices": {"OP": 2.5, "SOL": 100}}
 ]
}`

func importState(t *testing.T, st *datastore.Store) {
	t.Helper()
	in, err := ReadImport(strings.NewReader(stateFile))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutEquityBaseline(ctx, "acct", *in.Baseline); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutCashFlows(ctx, "acct", in.Flows); err != nil {
		t.Fatal(err)
	}
	if err := st.PutEquitySnapshots(ctx, "acct", in.Snapshots); err != nil {
		t.Fatal(err)
	}
}

func TestReportFollowsTrackPy(t *testing.T) {
	st := store(t)
	importState(t, st)
	r, err := Assemble(ctx, st, "acct", Options{By: "day"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Baseline.Value != "250" || r.Baseline.Source != "import" || len(r.Rows) != 2 || r.Total != 2 {
		t.Fatalf("%+v", r)
	}
	// 3 Nov: value 340, money in 350, hold 100 x 1.9 + 50 + 100 = 340.
	first := r.Rows[0]
	if first.Period != "2026-11-03" || first.Value != "340" || first.MoneyIn != "350" || first.Hold != "340" || first.Market != "-10" ||
		first.Trading != "0" || first.Result != "-10" || first.Flows != "100" || first.ResultChange != "-10" {
		t.Errorf("first: %+v", first)
	}
	// 5 Nov closes at 20:00: value 520, money in 440, hold 100 x 2.5 + 50 + 100 + 1 SOL x 100 = 500.
	last := *r.Latest
	if last.Period != "2026-11-05" || last.AsOf != "2026-11-05T20:00:00Z" || last.Value != "520" || last.MoneyIn != "440" || last.Hold != "500" ||
		last.Market != "60" || last.Trading != "20" || last.Result != "80" || last.TradingPct != "4.5455" || last.Flows != "90" ||
		last.MarketChange != "70" || last.TradingChange != "20" || last.Partial {
		t.Errorf("last: %+v", last)
	}
	month, _ := Assemble(ctx, st, "acct", Options{By: "month"})
	if len(month.Rows) != 1 || month.Rows[0].Period != "2026-11" || month.Rows[0].Trading != "20" {
		t.Errorf("month: %+v", month.Rows)
	}
	if limited, _ := Assemble(ctx, st, "acct", Options{Limit: 1}); len(limited.Rows) != 1 || limited.Total != 2 || limited.Rows[0].Period != "2026-11-05" {
		t.Errorf("limit: %+v", limited.Rows)
	}
	r.HideAmounts()
	if r.Latest.Value != "" || r.Latest.Trading != "" || r.Latest.TradingPct != "4.5455" || r.Baseline.Value != "" {
		t.Errorf("hidden: %+v", r.Latest)
	}
	// Importing the same file again adds nothing.
	in, _ := ReadImport(strings.NewReader(stateFile))
	if added, _, _ := st.PutCashFlows(ctx, "acct", in.Flows); added != 0 {
		t.Errorf("re-import added %d flows", added)
	}
}

func TestReadImportRefusesBadInput(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{}`, "no baseline"},
		{`{"baseline":{"time":"yesterday","holdings":{"OP":1},"prices":{"OP":1}}}`, "RFC 3339"},
		{`{"baseline":{"time":"2026-11-01T00:00:00Z","holdings":{"OP":1}}}`, "OP price"},
		{`{"deposits":[{"time":"2026-11-01T00:00:00Z","asset":"USDT"}]}`, "amount"},
		{`{"deposits":[{"time":"2026-11-01T00:00:00Z","amount":-5}]}`, "positive"},
		{`{"deposits":[{"time":"2026-11-01T00:00:00Z","amount":5},{"time":"2026-11-01T00:00:00Z","amount":5}]}`, "twice"},
		{`{"snapshots":[{"time":"2026-11-01T00:00:00Z","holdings":{"OP":-1}}]}`, "non-negative"},
	} {
		if _, err := ReadImport(strings.NewReader(c.in)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.in, err)
		}
	}
	in, err := ReadImport(strings.NewReader(`{"withdrawals":[{"time":"2026-11-01T00:00:00Z","amount":50,"asset":"SOL","qty":0.5}],
 "snapshots":[{"time":"2026-11-01T00:00:00Z","holdings":{"ARB":10,"USDT":1e-05}}]}`))
	if err != nil || in.Flows[0].Qty != "-0.5" || in.Flows[0].Value != "-50" || in.Flows[0].Ccy != "SOL" || !in.Snapshots[0].Partial || in.Snapshots[0].Value != "0.00001" {
		t.Fatalf("%+v %v", in, err)
	}
}

type fakeFlows struct {
	deposits    []okx.Deposit
	withdrawals []okx.Withdrawal
	calls       []string
}

func (f *fakeFlows) DepositHistory(_ context.Context, before int64) ([]okx.Deposit, error) {
	f.calls = append(f.calls, "dep "+strconv.FormatInt(before, 10))
	var out []okx.Deposit
	for _, d := range f.deposits {
		if ts, _ := strconv.ParseInt(string(d.Ts), 10, 64); before == 0 || ts < before {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *fakeFlows) WithdrawalHistory(_ context.Context, before int64) ([]okx.Withdrawal, error) {
	f.calls = append(f.calls, "wd "+strconv.FormatInt(before, 10))
	return f.withdrawals, nil
}

func ts(s string) okx.Text {
	t, _ := time.Parse(time.RFC3339, s)
	return okx.Text(strconv.FormatInt(t.UnixMilli(), 10))
}

func TestDetectAndAccept(t *testing.T) {
	st := store(t)
	importState(t, st)
	ex := &fakeFlows{
		deposits: []okx.Deposit{
			{Ccy: "SOL", Amt: "1", Ts: ts("2026-11-04T00:30:00Z"), State: "2", DepID: "secret-dep-1"},    // the declared SOL deposit
			{Ccy: "USDT", Amt: "40", Ts: ts("2026-11-06T09:00:00Z"), State: "1", DepID: "secret-dep-2"},  // new, not declared
			{Ccy: "USDT", Amt: "10", Ts: ts("2026-11-06T10:00:00Z"), State: "0", DepID: "secret-dep-3"},  // still pending
			{Ccy: "USDT", Amt: "500", Ts: ts("2026-10-01T00:00:00Z"), State: "2", DepID: "secret-dep-0"}, // before the baseline
		},
		withdrawals: []okx.Withdrawal{
			{Ccy: "USDT", Amt: "20", Fee: "1", FeeCcy: "USDT", Ts: ts("2026-11-07T00:00:00Z"), State: "2", WdID: "secret-wd-1"},
			{Ccy: "SOL", Amt: "0.1", Fee: "0.5", FeeCcy: "USDT", Ts: ts("2026-11-07T01:00:00Z"), State: "-2", WdID: "secret-wd-2"},
		},
	}
	since, err := DetectSince(ctx, st, "acct", time.Now())
	if err != nil || since.Format(time.RFC3339) != "2026-11-01T00:00:00Z" {
		t.Fatal(since, err)
	}
	priced := 0
	price := func(_ context.Context, asset string, at time.Time) (*big.Rat, error) {
		priced++
		return big.NewRat(91, 1), nil
	}
	rep, err := Detect(ctx, st, ex, DetectOptions{Account: "acct", Since: since, Price: price})
	if err != nil || rep.Added != 6 || rep.Requests != 2 || rep.Truncated || priced != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	flows, _ := st.CashFlows(ctx, "acct")
	for _, f := range flows {
		if strings.Contains(f.Key, "secret") || strings.Contains(f.Note, "secret") {
			t.Fatalf("an OKX record ID was kept: %+v", f)
		}
	}
	s, _ := Load(ctx, st, "acct")
	eff, check := Effective(s.Flows, s.Baseline.TsMS, s.AcceptedFrom)
	// Not accepted: only the declared flows count; the SOL deposit matches.
	if len(eff) != 2 || check.Accepted || check.Declared != 2 || check.Detected != 3 || check.Matched != 1 || len(check.DetectedOnly) != 2 ||
		len(check.DeclaredOnly) != 1 || check.DeclaredOnly[0].Currency != "USDT" || len(check.Pending) != 1 || check.DetectedUSDT != "110" {
		t.Fatalf("%d %+v", len(eff), check)
	}
	if check.DetectedOnly[1].Quantity != "-21" || check.DetectedOnly[1].Value != "-21" {
		t.Errorf("withdrawal with its fee: %+v", check.DetectedOnly[1])
	}
	r, _ := Assemble(ctx, st, "acct", Options{})
	if len(r.Notes) < 2 || !strings.Contains(r.Notes[0], "value flows -accept") {
		t.Errorf("notes: %v", r.Notes)
	}
	// Accepted from 6 Nov: the later deposit and withdrawal count.
	if err := Accept(ctx, st, "acct", time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	s, _ = Load(ctx, st, "acct")
	eff, check = Effective(s.Flows, s.Baseline.TsMS, s.AcceptedFrom)
	if len(eff) != 4 || !check.Accepted || !check.DetectedOnly[0].Counted {
		t.Fatalf("%d %+v", len(eff), check)
	}
	// The pending deposit settles; its state changes, nothing is added.
	ex.deposits[2].State = "2"
	rep, _ = Detect(ctx, st, ex, DetectOptions{Account: "acct", Since: since, Price: price})
	if rep.Added != 0 || rep.Updated != 1 {
		t.Fatalf("%+v", rep)
	}
}

func TestFirstSnapshotIsTheBaseline(t *testing.T) {
	st := store(t)
	if _, err := Assemble(ctx, st, "acct", Options{}); err != ErrEmpty {
		t.Fatal(err)
	}
	snap := datastore.EquitySnapshot{TsMS: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli(), Source: "okx", Value: "300",
		Holdings: map[string]string{"BTC": "0.001", "USDT": "200"}, Prices: map[string]string{"BTC": "100000"}}
	later := snap
	later.TsMS += 86_400_000
	later.Value, later.Prices = "310", map[string]string{"BTC": "110000"}
	if err := st.PutEquitySnapshots(ctx, "acct", []datastore.EquitySnapshot{snap, later}); err != nil {
		t.Fatal(err)
	}
	r, err := Assemble(ctx, st, "acct", Options{})
	if err != nil || r.Baseline.Source != "first_snapshot" || r.Baseline.Value != "300" || r.Latest.Market != "10" || r.Latest.Trading != "0" {
		t.Fatalf("%+v %v", r, err)
	}
}
