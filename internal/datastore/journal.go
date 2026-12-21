package datastore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// JournalOrder is one order of the account journal (PL-08). Kind is order
// for a regular order and algo for a trigger, trailing stop or TP/SL.
type JournalOrder struct {
	ID           int64
	Kind         string
	ClientID     string
	OrderID      string
	Instrument   string
	InstType     string
	Tool         string
	Tag          string
	OKXTag       string
	Side         string
	PosSide      string
	OrdType      string
	Size         string
	SizeUnit     string
	Price        string
	TriggerPrice string
	// The take-profit and stop-loss legs of a TP/SL or OCO algo order, or
	// the TP/SL attached to a regular order. An order price of -1 is a
	// market order.
	TPTrigger          string
	TPPrice            string
	SLTrigger          string
	SLPrice            string
	ReduceOnly         bool
	Closes             string
	ParentAlgoID       string
	ParentAlgoClientID string
	AttachClientID     string
	Reason             string
	Plan               string
	State              string
	Filled             string
	AvgPrice           string
	Fee                string
	FeeCcy             string
	CreatedMS          int64
	UpdatedMS          int64
}

// JournalEvent is one change recorded for an order.
type JournalEvent struct {
	AtMS   int64
	Event  string
	Detail string
}

// JournalFill is one execution read from OKX.
type JournalFill struct {
	BillID     string
	InstType   string
	Instrument string
	TradeID    string
	OrderID    string
	ClientID   string
	Side       string
	PosSide    string
	ExecType   string
	Price      string
	Size       string
	Fee        string
	FeeCcy     string
	PnL        string
	OKXTag     string
	TsMS       int64
}

// Label tags an order after the fact. It changes the journal only.
type Label struct {
	OrderID string
	Tag     string
	Closes  string
	Note    string
	AtMS    int64
}

const orderColumns = `id, kind, client_id, order_id, instrument, inst_type, tool, tag, okx_tag, side, pos_side,
 ord_type, size, size_unit, price, trigger_price, reduce_only, closes, parent_algo_id, parent_algo_client_id,
 attach_client_id, reason, plan, state, filled, avg_price, fee, fee_ccy, created_ms, updated_ms,
 tp_trigger_price, tp_order_price, sl_trigger_price, sl_order_price`

func scanOrder(row interface{ Scan(...any) error }) (JournalOrder, error) {
	var o JournalOrder
	err := row.Scan(&o.ID, &o.Kind, &o.ClientID, &o.OrderID, &o.Instrument, &o.InstType, &o.Tool, &o.Tag, &o.OKXTag,
		&o.Side, &o.PosSide, &o.OrdType, &o.Size, &o.SizeUnit, &o.Price, &o.TriggerPrice, &o.ReduceOnly, &o.Closes,
		&o.ParentAlgoID, &o.ParentAlgoClientID, &o.AttachClientID, &o.Reason, &o.Plan, &o.State, &o.Filled,
		&o.AvgPrice, &o.Fee, &o.FeeCcy, &o.CreatedMS, &o.UpdatedMS, &o.TPTrigger, &o.TPPrice, &o.SLTrigger, &o.SLPrice)
	return o, err
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func validOrder(o JournalOrder) error {
	switch {
	case o.Kind != "order" && o.Kind != "algo":
		return fmt.Errorf("journal: kind must be order or algo")
	case o.ClientID == "" && o.OrderID == "":
		return errors.New("journal: an order needs an order or client ID")
	case o.Instrument == "" || o.State == "":
		return errors.New("journal: an order needs an instrument and a state")
	}
	return nil
}

func insertOrder(ctx context.Context, q querier, account string, o JournalOrder) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO journal_orders(account, kind, client_id, order_id, instrument, inst_type,
 tool, tag, okx_tag, side, pos_side, ord_type, size, size_unit, price, trigger_price, reduce_only, closes,
 parent_algo_id, parent_algo_client_id, attach_client_id, reason, plan, state, filled, avg_price, fee, fee_ccy,
 created_ms, updated_ms, tp_trigger_price, tp_order_price, sl_trigger_price, sl_order_price)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		account, o.Kind, o.ClientID, o.OrderID, o.Instrument, o.InstType, o.Tool, o.Tag, o.OKXTag, o.Side, o.PosSide,
		o.OrdType, o.Size, o.SizeUnit, o.Price, o.TriggerPrice, o.ReduceOnly, o.Closes, o.ParentAlgoID,
		o.ParentAlgoClientID, o.AttachClientID, o.Reason, o.Plan, o.State, o.Filled, o.AvgPrice, o.Fee, o.FeeCcy,
		o.CreatedMS, o.UpdatedMS, o.TPTrigger, o.TPPrice, o.SLTrigger, o.SLPrice)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func addEvent(ctx context.Context, q querier, id, at int64, event, detail string) error {
	_, err := q.ExecContext(ctx, "INSERT INTO journal_events(order_row, at_ms, event, detail) VALUES(?,?,?,?)", id, at, event, detail)
	return err
}

// RecordOrder adds an order to the journal with its first event, such as
// the intent written before the order is sent.
func (s *Store) RecordOrder(ctx context.Context, account string, o JournalOrder, event, detail string) (int64, error) {
	if err := validOrder(o); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	id, err := insertOrder(ctx, tx, account, o)
	if err != nil {
		return 0, err
	}
	if err = addEvent(ctx, tx, id, o.CreatedMS, event, detail); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// OrderChange updates a journal order. Empty fields are left unchanged.
type OrderChange struct {
	OrderID  string
	State    string
	Size     string
	Price    string
	Filled   string
	AvgPrice string
	Fee      string
	FeeCcy   string
}

// UpdateOrder applies a change and records its event.
func (s *Store) UpdateOrder(ctx context.Context, id int64, c OrderChange, at int64, event, detail string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE journal_orders SET
 order_id = CASE WHEN ?1 <> '' THEN ?1 ELSE order_id END,
 state = CASE WHEN ?2 <> '' THEN ?2 ELSE state END,
 size = CASE WHEN ?3 <> '' THEN ?3 ELSE size END,
 price = CASE WHEN ?4 <> '' THEN ?4 ELSE price END,
 filled = CASE WHEN ?5 <> '' THEN ?5 ELSE filled END,
 avg_price = CASE WHEN ?6 <> '' THEN ?6 ELSE avg_price END,
 fee = CASE WHEN ?7 <> '' THEN ?7 ELSE fee END,
 fee_ccy = CASE WHEN ?8 <> '' THEN ?8 ELSE fee_ccy END,
 updated_ms = ?9 WHERE id = ?10`, c.OrderID, c.State, c.Size, c.Price, c.Filled, c.AvgPrice, c.Fee, c.FeeCcy, at, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("journal: order %d not found", id)
	}
	if err = addEvent(ctx, tx, id, at, event, detail); err != nil {
		return err
	}
	return tx.Commit()
}

// FindOrder looks an order up by OKX ID, then by client ID.
func (s *Store) FindOrder(ctx context.Context, account, kind, orderID, clientID string) (JournalOrder, bool, error) {
	return findOrder(ctx, s.db, account, kind, orderID, clientID)
}

func findOrder(ctx context.Context, q querier, account, kind, orderID, clientID string) (JournalOrder, bool, error) {
	for _, key := range [][2]string{{"order_id", orderID}, {"client_id", clientID}} {
		if key[1] == "" {
			continue
		}
		o, err := scanOrder(q.QueryRowContext(ctx, "SELECT "+orderColumns+" FROM journal_orders WHERE account=? AND kind=? AND "+key[0]+"=?", account, kind, key[1]))
		if err == nil {
			return o, true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return o, false, err
		}
	}
	return JournalOrder{}, false, nil
}

// ObserveOrder merges an order seen on OKX into the journal. Observed fields
// replace the stored ones; local fields (tool, tag, reason, plan, closes) are
// kept, and only filled in when they are empty. It reports whether the
// order was added and whether its state changed.
func (s *Store) ObserveOrder(ctx context.Context, account string, o JournalOrder, at int64) (added, changed bool, err error) {
	if err = validOrder(o); err != nil {
		return false, false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, false, err
	}
	defer tx.Rollback()
	old, found, err := findOrder(ctx, tx, account, o.Kind, o.OrderID, o.ClientID)
	if err != nil {
		return false, false, err
	}
	if !found {
		if o.CreatedMS == 0 {
			o.CreatedMS = at
		}
		o.UpdatedMS = at
		id, err := insertOrder(ctx, tx, account, o)
		if err != nil {
			return false, false, err
		}
		if err = addEvent(ctx, tx, id, at, "seen", o.State); err != nil {
			return false, false, err
		}
		return true, true, tx.Commit()
	}
	keep := func(local, seen string) string {
		if local != "" {
			return local
		}
		return seen
	}
	observed := func(seen, local string) string {
		if seen != "" {
			return seen
		}
		return local
	}
	n := old
	n.OrderID, n.ClientID = observed(o.OrderID, old.OrderID), observed(o.ClientID, old.ClientID)
	n.InstType, n.OKXTag = observed(o.InstType, old.InstType), observed(o.OKXTag, old.OKXTag)
	n.Side, n.PosSide, n.OrdType = observed(o.Side, old.Side), observed(o.PosSide, old.PosSide), observed(o.OrdType, old.OrdType)
	n.Size, n.SizeUnit, n.Price = observed(o.Size, old.Size), observed(o.SizeUnit, old.SizeUnit), observed(o.Price, old.Price)
	n.TriggerPrice = observed(o.TriggerPrice, old.TriggerPrice)
	n.TPTrigger, n.TPPrice = observed(o.TPTrigger, old.TPTrigger), observed(o.TPPrice, old.TPPrice)
	n.SLTrigger, n.SLPrice = observed(o.SLTrigger, old.SLTrigger), observed(o.SLPrice, old.SLPrice)
	n.ReduceOnly = old.ReduceOnly || o.ReduceOnly
	n.ParentAlgoID, n.ParentAlgoClientID = observed(o.ParentAlgoID, old.ParentAlgoID), observed(o.ParentAlgoClientID, old.ParentAlgoClientID)
	n.Filled, n.AvgPrice = observed(o.Filled, old.Filled), observed(o.AvgPrice, old.AvgPrice)
	n.Fee, n.FeeCcy = observed(o.Fee, old.Fee), observed(o.FeeCcy, old.FeeCcy)
	n.Tool, n.Tag, n.Closes = keep(old.Tool, o.Tool), keep(old.Tag, o.Tag), keep(old.Closes, o.Closes)
	n.Reason, n.Plan, n.AttachClientID = keep(old.Reason, o.Reason), keep(old.Plan, o.Plan), keep(old.AttachClientID, o.AttachClientID)
	n.State = observed(o.State, old.State)
	if old.CreatedMS == 0 || (o.CreatedMS != 0 && o.CreatedMS < old.CreatedMS) {
		n.CreatedMS = o.CreatedMS
	}
	if n == old {
		return false, false, nil
	}
	n.UpdatedMS = at
	_, err = tx.ExecContext(ctx, `UPDATE journal_orders SET client_id=?, order_id=?, inst_type=?, tool=?, tag=?, okx_tag=?,
 side=?, pos_side=?, ord_type=?, size=?, size_unit=?, price=?, trigger_price=?, reduce_only=?, closes=?,
 parent_algo_id=?, parent_algo_client_id=?, attach_client_id=?, reason=?, plan=?, state=?, filled=?, avg_price=?,
 fee=?, fee_ccy=?, created_ms=?, updated_ms=?, tp_trigger_price=?, tp_order_price=?, sl_trigger_price=?,
 sl_order_price=? WHERE id=?`,
		n.ClientID, n.OrderID, n.InstType, n.Tool, n.Tag, n.OKXTag, n.Side, n.PosSide, n.OrdType, n.Size, n.SizeUnit,
		n.Price, n.TriggerPrice, n.ReduceOnly, n.Closes, n.ParentAlgoID, n.ParentAlgoClientID, n.AttachClientID,
		n.Reason, n.Plan, n.State, n.Filled, n.AvgPrice, n.Fee, n.FeeCcy, n.CreatedMS, n.UpdatedMS,
		n.TPTrigger, n.TPPrice, n.SLTrigger, n.SLPrice, n.ID)
	if err != nil {
		return false, false, err
	}
	changed = n.State != old.State
	if changed {
		if err = addEvent(ctx, tx, n.ID, at, "state", old.State+" -> "+n.State); err != nil {
			return false, false, err
		}
	} else if n.Closes != old.Closes {
		if err = addEvent(ctx, tx, n.ID, at, "closes", n.Closes); err != nil {
			return false, false, err
		}
	}
	return false, changed, tx.Commit()
}

// JournalOrders returns the account's orders created in [from, to), newest
// first. A zero bound is open.
func (s *Store) JournalOrders(ctx context.Context, account string, from, to int64) ([]JournalOrder, error) {
	if to == 0 {
		to = 1<<62 - 1
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+orderColumns+" FROM journal_orders WHERE account=? AND created_ms>=? AND created_ms<? ORDER BY created_ms DESC, id DESC", account, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalOrder
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// JournalEvents lists an order's events, oldest first.
func (s *Store) JournalEvents(ctx context.Context, id int64) ([]JournalEvent, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT at_ms, event, detail FROM journal_events WHERE order_row=? ORDER BY at_ms, rowid", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEvent
	for rows.Next() {
		var e JournalEvent
		if err := rows.Scan(&e.AtMS, &e.Event, &e.Detail); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// PutFills stores executions, ignoring those already known. It is atomic:
// a failure stores none.
func (s *Store) PutFills(ctx context.Context, account string, fills []JournalFill) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	added := 0
	for _, f := range fills {
		if f.BillID == "" || f.OrderID == "" || f.Instrument == "" {
			return 0, errors.New("journal: a fill needs a bill, order and instrument")
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO journal_fills(account, bill_id, inst_type, instrument, trade_id,
 order_id, client_id, side, pos_side, exec_type, price, size, fee, fee_ccy, pnl, okx_tag, ts_ms)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, account, f.BillID, f.InstType, f.Instrument, f.TradeID, f.OrderID,
			f.ClientID, f.Side, f.PosSide, f.ExecType, f.Price, f.Size, f.Fee, f.FeeCcy, f.PnL, f.OKXTag, f.TsMS)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		added += int(n)
	}
	return added, tx.Commit()
}

// HasFill reports whether an execution is already stored.
func (s *Store) HasFill(ctx context.Context, account, billID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM journal_fills WHERE account=? AND bill_id=?", account, billID).Scan(&n)
	return n > 0, err
}

// JournalFills returns the account's executions in [from, to), oldest
// first. A zero bound is open.
func (s *Store) JournalFills(ctx context.Context, account string, from, to int64) ([]JournalFill, error) {
	if to == 0 {
		to = 1<<62 - 1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT bill_id, inst_type, instrument, trade_id, order_id, client_id, side, pos_side,
 exec_type, price, size, fee, fee_ccy, pnl, okx_tag, ts_ms FROM journal_fills WHERE account=? AND ts_ms>=? AND ts_ms<?
 ORDER BY ts_ms, bill_id`, account, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalFill
	for rows.Next() {
		var f JournalFill
		if err := rows.Scan(&f.BillID, &f.InstType, &f.Instrument, &f.TradeID, &f.OrderID, &f.ClientID, &f.Side, &f.PosSide,
			&f.ExecType, &f.Price, &f.Size, &f.Fee, &f.FeeCcy, &f.PnL, &f.OKXTag, &f.TsMS); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PutLabels records labels, replacing earlier ones for the same order. A
// label with an empty tag and closes removes the order's label.
func (s *Store) PutLabels(ctx context.Context, account string, labels []Label) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, l := range labels {
		if strings.TrimSpace(l.OrderID) == "" {
			return 0, errors.New("journal: a label needs an order ID")
		}
		if l.Tag == "" && l.Closes == "" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM journal_labels WHERE account=? AND order_id=?", account, l.OrderID); err != nil {
				return 0, err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO journal_labels(account, order_id, tag, closes, note, at_ms) VALUES(?,?,?,?,?,?)
 ON CONFLICT(account, order_id) DO UPDATE SET tag=excluded.tag, closes=excluded.closes, note=excluded.note, at_ms=excluded.at_ms`,
			account, l.OrderID, l.Tag, l.Closes, l.Note, l.AtMS); err != nil {
			return 0, err
		}
	}
	return len(labels), tx.Commit()
}

// Labels returns the account's labels by order ID.
func (s *Store) Labels(ctx context.Context, account string) (map[string]Label, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT order_id, tag, closes, note, at_ms FROM journal_labels WHERE account=?", account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Label{}
	for rows.Next() {
		var l Label
		if err := rows.Scan(&l.OrderID, &l.Tag, &l.Closes, &l.Note, &l.AtMS); err != nil {
			return nil, err
		}
		out[l.OrderID] = l
	}
	return out, rows.Err()
}

// JournalCounts sums the journal for the data store statistics.
type JournalCounts struct {
	Orders int `json:"orders"`
	Fills  int `json:"fills"`
	Labels int `json:"labels"`
}

// JournalTotals counts journal rows across accounts.
func (s *Store) JournalTotals(ctx context.Context) (JournalCounts, error) {
	var c JournalCounts
	err := s.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM journal_orders), (SELECT count(*) FROM journal_fills),
 (SELECT count(*) FROM journal_labels)`).Scan(&c.Orders, &c.Fills, &c.Labels)
	return c, err
}

// JournalAccounts lists the account fingerprints the journal holds.
func (s *Store) JournalAccounts(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT account FROM journal_orders UNION SELECT account FROM journal_fills
 UNION SELECT account FROM journal_labels ORDER BY 1`)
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
