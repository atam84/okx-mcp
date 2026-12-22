// Package worth follows the account's value against the money put in
// (PL-10), as okx-trading's track.py does: the hold benchmark is the
// baseline holdings plus every deposit, a coin deposit held as that coin,
// valued at current prices. The result splits into a market part (the
// benchmark against the money in) and a trading part (the value against
// the benchmark).
package worth

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/portfolio"
)

// USDT is the unit of every value here.
const USDT = "USDT"

func rat(s string) (*big.Rat, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	return new(big.Rat).SetString(s)
}

func fmtRat(r *big.Rat) string { return portfolio.FormatDecimal(r, 8) }

func at(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// Counted reports whether a flow's state moves money: declared flows,
// credited deposits and completed withdrawals.
func Counted(f datastore.CashFlow) bool {
	return f.Source == "declared" || f.State == "credited" || f.State == "completed"
}

// FlowView shows one flow.
type FlowView struct {
	Time     string `json:"time"`
	Currency string `json:"currency"`
	Quantity string `json:"quantity,omitempty" jsonschema:"positive for money in, negative for money out"`
	Value    string `json:"value_usdt,omitempty" jsonschema:"USDT value on arrival"`
	Source   string `json:"source" jsonschema:"declared (imported) or detected (OKX deposit or withdrawal history)"`
	State    string `json:"state,omitempty" jsonschema:"detected flows: credited, completed, pending, canceled, failed or blocked"`
	Counted  bool   `json:"counted" jsonschema:"part of the money in"`
	Note     string `json:"note,omitempty"`
}

func view(f datastore.CashFlow, counted bool) FlowView {
	return FlowView{Time: at(f.TsMS), Currency: f.Ccy, Quantity: f.Qty, Value: f.Value, Source: f.Source, State: f.State, Counted: counted, Note: f.Note}
}

// FlowCheck compares declared flows with the ones OKX's histories show.
type FlowCheck struct {
	Accepted     bool       `json:"detection_accepted" jsonschema:"detected flows count automatically from accepted_from on"`
	AcceptedFrom string     `json:"accepted_from,omitempty"`
	Declared     int        `json:"declared"`
	DeclaredUSDT string     `json:"declared_usdt"`
	Detected     int        `json:"detected" jsonschema:"credited deposits and completed withdrawals since the baseline"`
	DetectedUSDT string     `json:"detected_usdt"`
	Matched      int        `json:"matched" jsonschema:"declared flows OKX also shows (same currency, quantity within 1%, within 3 days)"`
	DeclaredOnly []FlowView `json:"declared_only,omitempty" jsonschema:"declared flows OKX's histories do not show, such as P2P or card purchases"`
	DetectedOnly []FlowView `json:"detected_only,omitempty" jsonschema:"detected flows not declared; counted only from accepted_from on"`
	Pending      []FlowView `json:"pending,omitempty" jsonschema:"deposits or withdrawals not settled yet, not counted"`
}

// flowQty is the quantity a flow is compared on: its quantity, or its
// value for a USDT flow given by value only.
func flowQty(f datastore.CashFlow) (*big.Rat, bool) {
	if q, ok := rat(f.Qty); ok {
		return q, true
	}
	if f.Ccy == USDT {
		return rat(f.Value)
	}
	return nil, false
}

// match pairs declared and detected flows: same currency and sign,
// quantities within 1%, times within 3 days, closest time first.
func match(declared, detected []datastore.CashFlow) map[int]int {
	pairs := map[int]int{} // detected index -> declared index
	used := map[int]bool{}
	type cand struct {
		det, dec int
		gap      int64
	}
	var cands []cand
	for i, d := range detected {
		dq, ok := flowQty(d)
		if !ok {
			continue
		}
		for j, c := range declared {
			cq, ok := flowQty(c)
			if !ok || c.Ccy != d.Ccy || cq.Sign() != dq.Sign() || cq.Sign() == 0 {
				continue
			}
			diff := new(big.Rat).Sub(dq, cq)
			diff.Abs(diff)
			limit := new(big.Rat).Mul(new(big.Rat).Abs(cq), big.NewRat(1, 100))
			gap := d.TsMS - c.TsMS
			if gap < 0 {
				gap = -gap
			}
			if diff.Cmp(limit) <= 0 && gap <= (3*24*time.Hour).Milliseconds() {
				cands = append(cands, cand{i, j, gap})
			}
		}
	}
	sort.SliceStable(cands, func(a, b int) bool { return cands[a].gap < cands[b].gap })
	for _, c := range cands {
		if _, ok := pairs[c.det]; ok || used[c.dec] {
			continue
		}
		pairs[c.det], used[c.dec] = c.dec, true
	}
	return pairs
}

// Effective returns the flows that make the money in, and the comparison
// of declared and detected flows. Flows before the baseline are left out;
// a detected flow counts once credited or completed, unmatched, and from
// the acceptance time on (never when acceptedFrom is 0).
func Effective(flows []datastore.CashFlow, baselineMS, acceptedFrom int64) ([]datastore.CashFlow, FlowCheck) {
	var declared, detected []datastore.CashFlow
	check := FlowCheck{Accepted: acceptedFrom > 0, AcceptedFrom: at(acceptedFrom)}
	for _, f := range flows {
		if f.TsMS < baselineMS {
			continue
		}
		switch {
		case f.Source == "declared":
			declared = append(declared, f)
		case Counted(f):
			detected = append(detected, f)
		case f.State == "pending":
			check.Pending = append(check.Pending, view(f, false))
		}
	}
	pairs := match(declared, detected)
	matchedDeclared := map[int]bool{}
	for _, j := range pairs {
		matchedDeclared[j] = true
	}
	out := append([]datastore.CashFlow{}, declared...)
	sum := func(list []datastore.CashFlow) string {
		t := new(big.Rat)
		for _, f := range list {
			if v, ok := rat(f.Value); ok {
				t.Add(t, v)
			}
		}
		return fmtRat(t)
	}
	check.Declared, check.DeclaredUSDT = len(declared), sum(declared)
	check.Detected, check.DetectedUSDT, check.Matched = len(detected), sum(detected), len(pairs)
	for j, f := range declared {
		if !matchedDeclared[j] {
			check.DeclaredOnly = append(check.DeclaredOnly, view(f, true))
		}
	}
	for i, f := range detected {
		if _, ok := pairs[i]; ok {
			continue
		}
		counted := acceptedFrom > 0 && f.TsMS >= acceptedFrom
		check.DetectedOnly = append(check.DetectedOnly, view(f, counted))
		if counted {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].TsMS < out[b].TsMS })
	return out, check
}

// Baseline is where the benchmark starts.
type Baseline struct {
	TsMS     int64
	Holdings map[string]string
	Prices   map[string]string
	Source   string // import or first_snapshot
}

// BaselineView shows the baseline.
type BaselineView struct {
	Time   string   `json:"time"`
	Value  string   `json:"value_usdt" jsonschema:"at the baseline's own prices: the first part of the money in"`
	Assets []string `json:"assets"`
	Source string   `json:"source" jsonschema:"import (okx-mcp value import) or first_snapshot"`
}

// Options selects the report.
type Options struct {
	By    string // day or month
	From  int64
	To    int64
	Limit int
}

// Row is the account at the end of one day or month.
type Row struct {
	Period        string   `json:"period" jsonschema:"UTC day (YYYY-MM-DD) or month (YYYY-MM)"`
	AsOf          string   `json:"as_of" jsonschema:"time of the period's last snapshot"`
	Value         string   `json:"value_usdt" jsonschema:"Trading + Funding + Simple Earn Flexible"`
	MoneyIn       string   `json:"money_in_usdt" jsonschema:"baseline value plus deposits less withdrawals, each at its value on arrival"`
	Flows         string   `json:"flows_usdt,omitempty" jsonschema:"money put in (or taken out) during the period"`
	Hold          string   `json:"hold_usdt,omitempty" jsonschema:"the benchmark: baseline holdings and deposits kept as they came, at the period's prices"`
	Result        string   `json:"result_usdt" jsonschema:"value - money in = market + trading"`
	Market        string   `json:"market_usdt,omitempty" jsonschema:"hold - money in: what holding would have made"`
	Trading       string   `json:"trading_usdt,omitempty" jsonschema:"value - hold: the trading result (track.py edge)"`
	ResultPct     string   `json:"result_pct,omitempty" jsonschema:"result / money in, in percent"`
	TradingPct    string   `json:"trading_pct,omitempty" jsonschema:"trading / money in, in percent"`
	ResultChange  string   `json:"result_change_usdt,omitempty" jsonschema:"since the previous row (since the baseline for the first)"`
	MarketChange  string   `json:"market_change_usdt,omitempty"`
	TradingChange string   `json:"trading_change_usdt,omitempty"`
	Partial       bool     `json:"partial,omitempty" jsonschema:"some value is unknown: see missing"`
	Missing       []string `json:"missing,omitempty"`
}

// Report follows the value against the money in.
type Report struct {
	By       string       `json:"by"`
	Baseline BaselineView `json:"baseline"`
	Latest   *Row         `json:"latest,omitempty"`
	Rows     []Row        `json:"rows"`
	Total    int          `json:"periods" jsonschema:"periods with a snapshot, before the limit"`
	Flows    FlowCheck    `json:"flows"`
	Notes    []string     `json:"notes,omitempty"`
}

// value sums quantities at prices; USDT counts at 1. It lists the assets
// without a price.
func value(holdings, prices map[string]string) (*big.Rat, []string) {
	total := new(big.Rat)
	var missing []string
	for asset, q := range holdings {
		qty, ok := rat(q)
		if !ok {
			missing = append(missing, asset+" quantity")
			continue
		}
		if qty.Sign() == 0 {
			continue
		}
		price, ok := priceOf(asset, prices)
		if !ok {
			missing = append(missing, asset+" price")
			continue
		}
		total.Add(total, new(big.Rat).Mul(qty, price))
	}
	sort.Strings(missing)
	return total, missing
}

func priceOf(asset string, prices map[string]string) (*big.Rat, bool) {
	if asset == USDT {
		return big.NewRat(1, 1), true
	}
	return rat(prices[asset])
}

type point struct {
	moneyIn, hold *big.Rat
	missing       []string
}

// measure computes money in and hold at a snapshot.
func measure(b Baseline, flows []datastore.CashFlow, snap datastore.EquitySnapshot, baseValue *big.Rat) point {
	p := point{moneyIn: new(big.Rat).Set(baseValue)}
	hold, missing := value(b.Holdings, snap.Prices)
	p.missing = append(p.missing, missing...)
	for _, f := range flows {
		if f.TsMS > snap.TsMS {
			break
		}
		v, ok := rat(f.Value)
		if !ok {
			p.missing = append(p.missing, fmt.Sprintf("%s flow of %s without value", f.Ccy, at(f.TsMS)))
			continue
		}
		p.moneyIn.Add(p.moneyIn, v)
		// track.py: a coin flow with a quantity is held as that coin.
		if q, ok := rat(f.Qty); ok && f.Ccy != USDT {
			price, ok := priceOf(f.Ccy, snap.Prices)
			if !ok {
				p.missing = append(p.missing, f.Ccy+" price")
				continue
			}
			hold.Add(hold, new(big.Rat).Mul(q, price))
		} else {
			hold.Add(hold, v)
		}
	}
	p.hold = hold
	return p
}

func pct(part, whole *big.Rat) string {
	if whole.Sign() == 0 {
		return ""
	}
	r := new(big.Rat).Quo(part, whole)
	r.Mul(r, big.NewRat(100, 1))
	return portfolio.FormatDecimal(r, 4)
}

// Build computes the report from a baseline, the snapshots (oldest first)
// and the flows that make the money in.
func Build(b Baseline, snaps []datastore.EquitySnapshot, flows []datastore.CashFlow, check FlowCheck, o Options) (Report, error) {
	if o.By == "" {
		o.By = "day"
	}
	if o.By != "day" && o.By != "month" {
		return Report{}, fmt.Errorf("by must be day or month")
	}
	baseValue, missing := value(b.Holdings, b.Prices)
	if len(missing) > 0 {
		return Report{}, fmt.Errorf("the baseline lacks %s", strings.Join(missing, ", "))
	}
	assets := make([]string, 0, len(b.Holdings))
	for a := range b.Holdings {
		assets = append(assets, a)
	}
	sort.Strings(assets)
	r := Report{By: o.By, Rows: []Row{}, Flows: check,
		Baseline: BaselineView{Time: at(b.TsMS), Value: fmtRat(baseValue), Assets: assets, Source: b.Source}}
	layout := time.DateOnly
	if o.By == "month" {
		layout = "2006-01"
	}
	// The last snapshot of each period closes it.
	var closes []datastore.EquitySnapshot
	for _, s := range snaps {
		if s.TsMS < b.TsMS {
			continue
		}
		period := time.UnixMilli(s.TsMS).UTC().Format(layout)
		if n := len(closes); n > 0 && time.UnixMilli(closes[n-1].TsMS).UTC().Format(layout) == period {
			closes[n-1] = s
			continue
		}
		closes = append(closes, s)
	}
	prevResult, prevMarket, prevTrading := new(big.Rat), new(big.Rat), new(big.Rat)
	prevMS := b.TsMS
	for _, s := range closes {
		row := Row{Period: time.UnixMilli(s.TsMS).UTC().Format(layout), AsOf: at(s.TsMS), Value: s.Value, Partial: s.Partial}
		if s.Partial {
			row.Missing = append(row.Missing, "the snapshot's valuation was partial"+strings.TrimPrefix(" ("+s.Note+")", " ()"))
		}
		v, ok := rat(s.Value)
		p := measure(b, flows, s, baseValue)
		in := new(big.Rat)
		for _, f := range flows {
			if f.TsMS > prevMS && f.TsMS <= s.TsMS {
				if fv, ok := rat(f.Value); ok {
					in.Add(in, fv)
				}
			}
		}
		if in.Sign() != 0 {
			row.Flows = fmtRat(in)
		}
		row.MoneyIn = fmtRat(p.moneyIn)
		if ok {
			result := new(big.Rat).Sub(v, p.moneyIn)
			row.Result, row.ResultPct = fmtRat(result), pct(result, p.moneyIn)
			row.ResultChange = fmtRat(new(big.Rat).Sub(result, prevResult))
			prevResult = result
		}
		row.Missing = append(row.Missing, p.missing...)
		if len(p.missing) == 0 && ok {
			market := new(big.Rat).Sub(p.hold, p.moneyIn)
			trading := new(big.Rat).Sub(v, p.hold)
			row.Hold, row.Market, row.Trading = fmtRat(p.hold), fmtRat(market), fmtRat(trading)
			row.TradingPct = pct(trading, p.moneyIn)
			row.MarketChange = fmtRat(new(big.Rat).Sub(market, prevMarket))
			row.TradingChange = fmtRat(new(big.Rat).Sub(trading, prevTrading))
			prevMarket, prevTrading = market, trading
		}
		row.Partial = row.Partial || len(row.Missing) > 0
		prevMS = s.TsMS
		if s.TsMS >= o.From && (o.To == 0 || s.TsMS < o.To) {
			r.Rows = append(r.Rows, row)
		}
	}
	r.Total = len(r.Rows)
	if len(r.Rows) > 0 {
		last := r.Rows[len(r.Rows)-1]
		r.Latest = &last
	}
	if o.Limit > 0 && len(r.Rows) > o.Limit {
		r.Rows = r.Rows[len(r.Rows)-o.Limit:]
	}
	if !check.Accepted && len(check.DetectedOnly) > 0 {
		r.Notes = append(r.Notes, "detected deposits or withdrawals are not counted until the user compares them with the declared ones and runs okx-mcp value flows -accept")
	}
	if len(check.Pending) > 0 {
		r.Notes = append(r.Notes, "pending deposits or withdrawals are not counted yet")
	}
	r.Notes = append(r.Notes, "P2P, card and fiat purchases do not appear in OKX's deposit history: declare them with okx-mcp value import")
	return r, nil
}
