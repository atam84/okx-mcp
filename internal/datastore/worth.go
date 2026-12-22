package datastore

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// EquitySnapshot is the account's value at one time, with the quantities
// and USDT prices it was computed from.
type EquitySnapshot struct {
	TsMS     int64
	Source   string // okx or import
	Value    string
	Trading  string
	Funding  string
	Earn     string
	Holdings map[string]string
	Prices   map[string]string
	Partial  bool
	Note     string
}

// EquityBaseline is what the account held when the follow-up started.
type EquityBaseline struct {
	TsMS     int64
	Holdings map[string]string
	Prices   map[string]string
	Note     string
	SetMS    int64
}

// CashFlow is money put in (positive quantity) or taken out (negative).
type CashFlow struct {
	Key    string
	Source string // declared or detected
	TsMS   int64
	Ccy    string
	Qty    string // empty when only the value on arrival is known
	Value  string // USDT value on arrival, signed; empty when unknown
	State  string
	Note   string
}

// EquityCounts sizes the value history.
type EquityCounts struct {
	Snapshots int `json:"snapshots"`
	Flows     int `json:"cash_flows"`
	Baselines int `json:"baselines"`
}

func encodeMap(m map[string]string) string {
	if m == nil {
		m = map[string]string{}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func decodeMap(s string) (map[string]string, error) {
	m := map[string]string{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		return nil, errors.New("datastore: unreadable holdings or prices")
	}
	return m, nil
}

// PutEquitySnapshots stores snapshots, replacing one at the same time.
func (s *Store) PutEquitySnapshots(ctx context.Context, account string, list []EquitySnapshot) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range list {
		if _, err := tx.ExecContext(ctx, `INSERT INTO equity_snapshots(account, ts_ms, source, value_usdt, trading_usdt, funding_usdt, earn_usdt,
 holdings, prices, partial, note) VALUES(?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(account, ts_ms) DO UPDATE SET source=excluded.source, value_usdt=excluded.value_usdt, trading_usdt=excluded.trading_usdt,
 funding_usdt=excluded.funding_usdt, earn_usdt=excluded.earn_usdt, holdings=excluded.holdings, prices=excluded.prices,
 partial=excluded.partial, note=excluded.note`,
			account, e.TsMS, e.Source, e.Value, e.Trading, e.Funding, e.Earn, encodeMap(e.Holdings), encodeMap(e.Prices), e.Partial, e.Note); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EquitySnapshots lists snapshots from from to to (0 is open), oldest first.
func (s *Store) EquitySnapshots(ctx context.Context, account string, from, to int64) ([]EquitySnapshot, error) {
	if to == 0 {
		to = 1<<63 - 1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ts_ms, source, value_usdt, trading_usdt, funding_usdt, earn_usdt, holdings, prices, partial, note
 FROM equity_snapshots WHERE account=? AND ts_ms>=? AND ts_ms<? ORDER BY ts_ms`, account, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EquitySnapshot
	for rows.Next() {
		var e EquitySnapshot
		var holdings, prices string
		if err := rows.Scan(&e.TsMS, &e.Source, &e.Value, &e.Trading, &e.Funding, &e.Earn, &holdings, &prices, &e.Partial, &e.Note); err != nil {
			return nil, err
		}
		if e.Holdings, err = decodeMap(holdings); err != nil {
			return nil, err
		}
		if e.Prices, err = decodeMap(prices); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// LastEquitySnapshot returns the newest snapshot of a source.
func (s *Store) LastEquitySnapshot(ctx context.Context, account, source string) (int64, bool, error) {
	var ts sql.NullInt64
	err := s.db.QueryRowContext(ctx, "SELECT max(ts_ms) FROM equity_snapshots WHERE account=? AND source=?", account, source).Scan(&ts)
	return ts.Int64, ts.Valid, err
}

// PutEquityBaseline replaces the account's baseline.
func (s *Store) PutEquityBaseline(ctx context.Context, account string, b EquityBaseline) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO equity_baselines(account, ts_ms, holdings, prices, note, set_ms) VALUES(?,?,?,?,?,?)
 ON CONFLICT(account) DO UPDATE SET ts_ms=excluded.ts_ms, holdings=excluded.holdings, prices=excluded.prices, note=excluded.note, set_ms=excluded.set_ms`,
		account, b.TsMS, encodeMap(b.Holdings), encodeMap(b.Prices), b.Note, b.SetMS)
	return err
}

// EquityBaseline returns the account's baseline, if one was set.
func (s *Store) EquityBaseline(ctx context.Context, account string) (EquityBaseline, bool, error) {
	var b EquityBaseline
	var holdings, prices string
	err := s.db.QueryRowContext(ctx, "SELECT ts_ms, holdings, prices, note, set_ms FROM equity_baselines WHERE account=?", account).
		Scan(&b.TsMS, &holdings, &prices, &b.Note, &b.SetMS)
	if errors.Is(err, sql.ErrNoRows) {
		return b, false, nil
	}
	if err != nil {
		return b, false, err
	}
	if b.Holdings, err = decodeMap(holdings); err != nil {
		return b, false, err
	}
	b.Prices, err = decodeMap(prices)
	return b, err == nil, err
}

// PutCashFlows adds flows and returns how many were new. A known detected
// flow takes its new state, and its value when it had none; a known
// declared flow is left as it is.
func (s *Store) PutCashFlows(ctx context.Context, account string, flows []CashFlow) (added, updated int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()
	for _, f := range flows {
		var state, value string
		err := tx.QueryRowContext(ctx, "SELECT state, value_usdt FROM cash_flows WHERE account=? AND key=?", account, f.Key).Scan(&state, &value)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			if _, err := tx.ExecContext(ctx, `INSERT INTO cash_flows(account, key, source, ts_ms, ccy, qty, value_usdt, state, note) VALUES(?,?,?,?,?,?,?,?,?)`,
				account, f.Key, f.Source, f.TsMS, f.Ccy, f.Qty, f.Value, f.State, f.Note); err != nil {
				return 0, 0, err
			}
			added++
		case err != nil:
			return 0, 0, err
		case f.Source == "detected" && (state != f.State || value == "" && f.Value != ""):
			if value == "" {
				value = f.Value
			}
			if _, err := tx.ExecContext(ctx, "UPDATE cash_flows SET state=?, value_usdt=? WHERE account=? AND key=?", f.State, value, account, f.Key); err != nil {
				return 0, 0, err
			}
			updated++
		}
	}
	return added, updated, tx.Commit()
}

// CashFlows lists the account's flows, oldest first.
func (s *Store) CashFlows(ctx context.Context, account string) ([]CashFlow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, source, ts_ms, ccy, qty, value_usdt, state, note FROM cash_flows
 WHERE account=? ORDER BY ts_ms, key`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CashFlow
	for rows.Next() {
		var f CashFlow
		if err := rows.Scan(&f.Key, &f.Source, &f.TsMS, &f.Ccy, &f.Qty, &f.Value, &f.State, &f.Note); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// EquityTotals counts value history rows across accounts.
func (s *Store) EquityTotals(ctx context.Context) (EquityCounts, error) {
	var c EquityCounts
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM equity_snapshots), (SELECT count(*) FROM cash_flows),
 (SELECT count(*) FROM equity_baselines)`).Scan(&c.Snapshots, &c.Flows, &c.Baselines)
	return c, err
}

// EquityAccounts lists the account fingerprints the value history holds.
func (s *Store) EquityAccounts(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT account FROM equity_snapshots UNION SELECT account FROM equity_baselines
 UNION SELECT account FROM cash_flows ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
