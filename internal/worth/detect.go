package worth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

// FlowReader reads the account's deposit and withdrawal histories: signed
// GET requests only.
type FlowReader interface {
	DepositHistory(ctx context.Context, before int64) ([]okx.Deposit, error)
	WithdrawalHistory(ctx context.Context, before int64) ([]okx.Withdrawal, error)
}

// PriceAt gives an asset's USDT price at a time.
type PriceAt func(ctx context.Context, asset string, t time.Time) (*big.Rat, error)

// DetectOptions configures one detection.
type DetectOptions struct {
	Account string
	// Since leaves out older records: the baseline time.
	Since time.Time
	Price PriceAt
	Pause func(context.Context) error
	// MaxPages bounds each history; 0 means 20 pages.
	MaxPages int
}

// DetectReport tells what one detection read.
type DetectReport struct {
	Requests    int      `json:"requests"`
	Deposits    int      `json:"deposits_read"`
	Withdrawals int      `json:"withdrawals_read"`
	Added       int      `json:"flows_added"`
	Updated     int      `json:"flows_updated"`
	Unpriced    []string `json:"unpriced,omitempty" jsonschema:"currencies whose price on arrival could not be read; the money in stays partial until a later detection prices them"`
	Truncated   bool     `json:"truncated,omitempty"`
}

// depositState names OKX's deposit states.
func depositState(code string) string {
	switch code {
	case "1", "2":
		return "credited"
	case "0", "8", "17":
		return "pending"
	}
	return "blocked"
}

// withdrawalState names OKX's withdrawal states.
func withdrawalState(code string) string {
	switch code {
	case "2":
		return "completed"
	case "-2":
		return "canceled"
	case "-1":
		return "failed"
	}
	return "pending"
}

// flowKey hides OKX's record ID behind a hash: the store can tell records
// apart without keeping their identifiers.
func flowKey(prefix, id string, parts ...string) string {
	if id == "" {
		id = strings.Join(parts, "|")
	}
	sum := sha256.Sum256([]byte(prefix + ":" + id))
	return prefix + ":" + hex.EncodeToString(sum[:10])
}

type detector struct {
	ctx    context.Context
	st     *datastore.Store
	o      DetectOptions
	report DetectReport
	known  map[string]datastore.CashFlow
}

func (d *detector) call() error {
	if d.report.Requests > 0 && d.o.Pause != nil {
		if err := d.o.Pause(d.ctx); err != nil {
			return err
		}
	}
	d.report.Requests++
	return nil
}

// valued sets the flow's value on arrival when it counts and lacks one.
func (d *detector) valued(f datastore.CashFlow) datastore.CashFlow {
	if old, ok := d.known[f.Key]; ok && old.Value != "" {
		f.Value = old.Value
		return f
	}
	if !Counted(f) {
		return f
	}
	q, _ := rat(f.Qty)
	if f.Ccy == USDT {
		f.Value = fmtRat(q)
		return f
	}
	if d.o.Price == nil {
		return f
	}
	price, err := d.o.Price(d.ctx, f.Ccy, time.UnixMilli(f.TsMS))
	if err != nil || price == nil || price.Sign() <= 0 {
		d.report.Unpriced = append(d.report.Unpriced, f.Ccy)
		return f
	}
	f.Value = fmtRat(new(big.Rat).Mul(q, price))
	return f
}

// Detect reads deposits and withdrawals since the baseline into the store.
// Only the currency, quantity, time, state and value on arrival are kept.
func Detect(ctx context.Context, st *datastore.Store, ex FlowReader, o DetectOptions) (DetectReport, error) {
	if o.Account == "" {
		return DetectReport{}, errors.New("worth: unknown account")
	}
	if o.MaxPages <= 0 {
		o.MaxPages = 20
	}
	d := &detector{ctx: ctx, st: st, o: o, known: map[string]datastore.CashFlow{}}
	flows, err := st.CashFlows(ctx, o.Account)
	if err != nil {
		return d.report, err
	}
	for _, f := range flows {
		d.known[f.Key] = f
	}
	since := o.Since.UnixMilli()
	var found []datastore.CashFlow
	before, done := int64(0), false
	for page := 0; page < o.MaxPages && !done; page++ {
		if err := d.call(); err != nil {
			return d.report, err
		}
		list, err := ex.DepositHistory(ctx, before)
		if err != nil {
			return d.report, fmt.Errorf("deposit history: %w", err)
		}
		d.report.Deposits += len(list)
		for _, r := range list {
			ts, _ := strconv.ParseInt(string(r.Ts), 10, 64)
			if ts <= 0 || r.Ccy == "" {
				continue
			}
			if before == 0 || ts < before {
				before = ts
			}
			if ts < since {
				done = true
				continue
			}
			if _, ok := rat(string(r.Amt)); !ok {
				return d.report, fmt.Errorf("deposit history: invalid amount")
			}
			found = append(found, datastore.CashFlow{Key: flowKey("dep", r.DepID, r.Ccy, string(r.Amt), string(r.Ts)), Source: "detected",
				TsMS: ts, Ccy: strings.ToUpper(r.Ccy), Qty: fmtRatText(string(r.Amt)), State: depositState(r.State)})
		}
		done = done || len(list) < okx.PageSize
	}
	d.report.Truncated = d.report.Truncated || !done
	before, done = 0, false
	for page := 0; page < o.MaxPages && !done; page++ {
		if err := d.call(); err != nil {
			return d.report, err
		}
		list, err := ex.WithdrawalHistory(ctx, before)
		if err != nil {
			return d.report, fmt.Errorf("withdrawal history: %w", err)
		}
		d.report.Withdrawals += len(list)
		for _, r := range list {
			ts, _ := strconv.ParseInt(string(r.Ts), 10, 64)
			if ts <= 0 || r.Ccy == "" {
				continue
			}
			if before == 0 || ts < before {
				before = ts
			}
			if ts < since {
				done = true
				continue
			}
			amt, ok := rat(string(r.Amt))
			if !ok {
				return d.report, fmt.Errorf("withdrawal history: invalid amount")
			}
			ccy, feeCcy := strings.ToUpper(r.Ccy), strings.ToUpper(r.FeeCcy)
			fee, hasFee := rat(string(r.Fee))
			out := new(big.Rat).Set(amt)
			// The network fee leaves the account too.
			if hasFee && (feeCcy == "" || feeCcy == ccy) {
				out.Add(out, fee)
			}
			state := withdrawalState(r.State)
			key := flowKey("wd", r.WdID, r.Ccy, string(r.Amt), string(r.Ts))
			found = append(found, datastore.CashFlow{Key: key, Source: "detected", TsMS: ts, Ccy: ccy, Qty: fmtRat(out.Neg(out)), State: state})
			if hasFee && fee.Sign() != 0 && feeCcy != "" && feeCcy != ccy {
				found = append(found, datastore.CashFlow{Key: key + ":fee", Source: "detected", TsMS: ts, Ccy: feeCcy,
					Qty: fmtRat(new(big.Rat).Neg(fee)), State: state, Note: "withdrawal fee"})
			}
		}
		done = done || len(list) < okx.PageSize
	}
	d.report.Truncated = d.report.Truncated || !done
	for i := range found {
		found[i] = d.valued(found[i])
	}
	added, updated, err := st.PutCashFlows(ctx, o.Account, found)
	d.report.Added, d.report.Updated = added, updated
	return d.report, err
}

func fmtRatText(s string) string {
	r, ok := rat(s)
	if !ok {
		return s
	}
	return fmtRat(r)
}
