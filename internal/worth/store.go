package worth

import (
	"context"
	"errors"
	"strconv"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/portfolio"
)

// ErrEmpty means there is nothing to report yet.
var ErrEmpty = errors.New("no baseline and no snapshot yet: record a snapshot (okx-mcp value record) or import a baseline (okx-mcp value import)")

func acceptKey(account string) string { return "equity:flows-from:" + account }

// AcceptedFrom returns when detected flows started to count, or 0.
func AcceptedFrom(ctx context.Context, st *datastore.Store, account string) (int64, error) {
	v, ok, err := st.Meta(ctx, acceptKey(account))
	if err != nil || !ok {
		return 0, err
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, errors.New("unreadable flow acceptance time")
	}
	return ms, nil
}

// Accept lets detected flows from the given time on count automatically.
func Accept(ctx context.Context, st *datastore.Store, account string, from time.Time) error {
	return st.SetMeta(ctx, acceptKey(account), strconv.FormatInt(from.UnixMilli(), 10))
}

// State is the stored value history of one account.
type State struct {
	Baseline     Baseline
	HasBaseline  bool
	Snapshots    []datastore.EquitySnapshot
	Flows        []datastore.CashFlow
	AcceptedFrom int64
}

// Load reads an account's value history. Without an imported baseline, the
// first snapshot is the baseline.
func Load(ctx context.Context, st *datastore.Store, account string) (State, error) {
	var s State
	b, ok, err := st.EquityBaseline(ctx, account)
	if err != nil {
		return s, err
	}
	if s.Snapshots, err = st.EquitySnapshots(ctx, account, 0, 0); err != nil {
		return s, err
	}
	if s.Flows, err = st.CashFlows(ctx, account); err != nil {
		return s, err
	}
	if s.AcceptedFrom, err = AcceptedFrom(ctx, st, account); err != nil {
		return s, err
	}
	switch {
	case ok:
		s.Baseline, s.HasBaseline = Baseline{TsMS: b.TsMS, Holdings: b.Holdings, Prices: b.Prices, Source: "import"}, true
	case len(s.Snapshots) > 0:
		first := s.Snapshots[0]
		s.Baseline, s.HasBaseline = Baseline{TsMS: first.TsMS, Holdings: first.Holdings, Prices: first.Prices, Source: "first_snapshot"}, true
	}
	return s, nil
}

// Assemble builds the report of an account from the store.
func Assemble(ctx context.Context, st *datastore.Store, account string, o Options) (Report, error) {
	s, err := Load(ctx, st, account)
	if err != nil {
		return Report{}, err
	}
	if !s.HasBaseline {
		return Report{}, ErrEmpty
	}
	flows, check := Effective(s.Flows, s.Baseline.TsMS, s.AcceptedFrom)
	return Build(s.Baseline, s.Snapshots, flows, check, o)
}

// Record stores a snapshot of the valued portfolio, unless one was taken
// from OKX less than MinGap ago.
func Record(ctx context.Context, st *datastore.Store, account string, p portfolio.Portfolio, graph portfolio.Graph, now time.Time) (bool, error) {
	last, ok, err := st.LastEquitySnapshot(ctx, account, "okx")
	if err != nil {
		return false, err
	}
	if ok && now.Sub(time.UnixMilli(last)) < MinGap {
		return false, nil
	}
	s, err := Load(ctx, st, account)
	if err != nil {
		return false, err
	}
	snap := FromPortfolio(p, graph, Benchmark(s.Baseline, s.Flows), now)
	return true, st.PutEquitySnapshots(ctx, account, []datastore.EquitySnapshot{snap})
}

// DetectSince is where flow detection starts: the baseline, or now when
// there is none yet.
func DetectSince(ctx context.Context, st *datastore.Store, account string, now time.Time) (time.Time, error) {
	s, err := Load(ctx, st, account)
	if err != nil || !s.HasBaseline {
		return now, err
	}
	return time.UnixMilli(s.Baseline.TsMS), nil
}

// HideAmounts removes USDT amounts and quantities and keeps percentages.
func (r *Report) HideAmounts() {
	r.Baseline.Value = ""
	hide := func(row *Row) {
		row.Value, row.MoneyIn, row.Flows, row.Hold, row.Result, row.Market, row.Trading = "", "", "", "", "", "", ""
		row.ResultChange, row.MarketChange, row.TradingChange = "", "", ""
	}
	for i := range r.Rows {
		hide(&r.Rows[i])
	}
	if r.Latest != nil {
		hide(r.Latest)
	}
	f := &r.Flows
	f.DeclaredUSDT, f.DetectedUSDT = "", ""
	for _, list := range [][]FlowView{f.DeclaredOnly, f.DetectedOnly, f.Pending} {
		for i := range list {
			list[i].Quantity, list[i].Value = "", ""
		}
	}
}
