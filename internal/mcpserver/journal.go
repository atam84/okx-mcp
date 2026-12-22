package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/okx"
)

// journalTicket follows the orders of one request from the intent, written
// before sending, to OKX's answer. When the intent could not be written,
// err is set and the request went on only because it cannot add risk.
type journalTicket struct {
	s     *service
	store *datastore.Store
	ids   []int64
	tool  string
	err   error
}

// journalIntent records the orders about to be sent. If the journal is
// unavailable, an order that opens or adds to a position is refused, while a
// stop, a reduction, a close or a cancellation goes on: the failure is
// logged and the next journal sync reads the order from OKX.
func (s *service) journalIntent(ctx context.Context, tool, uid string, increasing bool, rows ...datastore.JournalOrder) (*journalTicket, error) {
	t := &journalTicket{s: s, tool: tool}
	store, err := s.dataStore(ctx)
	if err == nil && uid == "" {
		err = errors.New("unknown account")
	}
	account := journal.Account(s.opts.Demo, uid)
	for _, row := range rows {
		if err != nil {
			break
		}
		var id int64
		id, err = store.RecordOrder(ctx, account, row, "intent", tool)
		t.ids = append(t.ids, id)
	}
	if err != nil {
		for _, id := range t.ids {
			if id > 0 {
				_ = store.UpdateOrder(ctx, id, datastore.OrderChange{State: "not_placed"}, s.opts.Now().UnixMilli(), "not_sent", "the journal failed for another order of the request")
			}
		}
		if increasing {
			return nil, fmt.Errorf("order journal unavailable, nothing was sent: %v. Orders that open or add to a position wait for the journal; on Spot that is every buy, a closes buy-back and a stop-buy included. Reductions, place_tp_sl, cash Spot sells, close_position and cancels still go through", err)
		}
		t.ids, t.err = nil, err
		s.logJournalFailure(tool, err)
		return t, nil
	}
	t.store = store
	return t, nil
}

// accepted records OKX's acknowledgement of the i-th order.
func (t *journalTicket) accepted(ctx context.Context, i int, orderID, state string) {
	t.update(ctx, i, datastore.OrderChange{OrderID: orderID, State: state}, "accepted", orderID)
}

// failed records why the i-th order was not acknowledged.
func (t *journalTicket) failed(ctx context.Context, i int, err error) {
	state := "rejected"
	if okx.OutcomeUnknown(err) {
		state = "unknown"
	}
	t.update(ctx, i, datastore.OrderChange{State: state}, state, err.Error())
}

func (t *journalTicket) update(ctx context.Context, i int, c datastore.OrderChange, event, detail string) {
	if t == nil || t.store == nil || i >= len(t.ids) {
		return
	}
	if err := t.store.UpdateOrder(context.WithoutCancel(ctx), t.ids[i], c, t.s.opts.Now().UnixMilli(), event, detail); err != nil {
		t.err = err
		t.s.logJournalFailure(t.tool, err)
	}
}

// annotate tells the caller when the journal missed part of the request.
func (t *journalTicket) annotate(result *OrderResult) {
	if t != nil && t.err != nil {
		result.Notes = append(result.Notes, "the order journal could not record this request ("+t.err.Error()+"); the next journal sync reads it from OKX")
	}
}

// logJournalFailure leaves a trace next to the refusal log. It is best
// effort: the order result carries a note in any case.
func (s *service) logJournalFailure(tool string, failure error) {
	dir, err := s.riskDir()
	if err == nil {
		err = os.MkdirAll(dir, 0700)
	}
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "journal-errors.jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	_ = json.NewEncoder(f).Encode(map[string]any{"at_ms": s.opts.Now().UnixMilli(), "tool": tool, "demo": s.opts.Demo, "error": failure.Error()})
}

// journalRow describes a prepared regular order for its intent.
func (o preparedOrder) journalRow(tool string, plan *entryPlan, closes string, at int64) datastore.JournalOrder {
	r := o.request
	row := datastore.JournalOrder{Kind: "order", ClientID: r.ClOrdID, Instrument: r.InstID, InstType: o.inst.InstType, Tool: tool,
		Tag: o.tag, OKXTag: r.Tag, Side: r.Side, PosSide: r.PosSide, OrdType: r.OrdType, Size: r.Sz,
		SizeUnit: sizeUnit(o.inst.InstType, r.TgtCcy), Price: r.Px, ReduceOnly: r.ReduceOnly, Closes: strings.TrimSpace(closes),
		State: "pending", CreatedMS: at, UpdatedMS: at}
	if len(r.AttachAlgoOrds) > 0 {
		a := r.AttachAlgoOrds[0]
		row.AttachClientID = a.AttachAlgoClOrdID
		row.TPTrigger, row.TPPrice, row.SLTrigger, row.SLPrice = journal.Legs(a.TpTriggerPx, a.TpOrdPx, a.SlTriggerPx, a.SlOrdPx)
	}
	if plan != nil {
		row.Reason = plan.Reason
		if b, err := json.Marshal(plan); err == nil {
			row.Plan = string(b)
		}
	}
	return row
}

// algoRow describes a standalone algo order for its intent.
func algoRow(tool, tag string, inst okx.Instrument, req okx.AlgoOrderRequest, closes string, at int64) datastore.JournalOrder {
	trigger := firstNonEmpty(req.TriggerPx, req.SlTriggerPx, req.TpTriggerPx, req.ActivePx)
	price := req.OrderPx
	if price == "-1" {
		price = ""
	}
	row := datastore.JournalOrder{Kind: "algo", ClientID: req.AlgoClOrdID, Instrument: req.InstID, InstType: inst.InstType, Tool: tool,
		Tag: tag, OKXTag: req.Tag, Side: req.Side, PosSide: req.PosSide, OrdType: req.OrdType, Size: req.Sz,
		SizeUnit: sizeUnit(inst.InstType, req.TgtCcy), Price: price, TriggerPrice: trigger, ReduceOnly: req.ReduceOnly,
		Closes: strings.TrimSpace(closes), State: "pending", CreatedMS: at, UpdatedMS: at}
	row.TPTrigger, row.TPPrice, row.SLTrigger, row.SLPrice = journal.Legs(req.TpTriggerPx, req.TpOrdPx, req.SlTriggerPx, req.SlOrdPx)
	return row
}

// journalChange records an amendment or a cancellation of an order the
// journal may not hold yet. It never blocks the request.
func (s *service) journalChange(ctx context.Context, uid, kind string, seen datastore.JournalOrder, change datastore.OrderChange, event, detail string) error {
	store, err := s.dataStore(ctx)
	if err != nil {
		return err
	}
	account := journal.Account(s.opts.Demo, uid)
	at := s.opts.Now().UnixMilli()
	o, found, err := store.FindOrder(ctx, account, kind, seen.OrderID, seen.ClientID)
	if err != nil {
		return err
	}
	if !found {
		if seen.Instrument == "" || seen.State == "" {
			return nil // the next sync reads it from OKX
		}
		if _, _, err := store.ObserveOrder(ctx, account, seen, at); err != nil {
			return err
		}
		if o, found, err = store.FindOrder(ctx, account, kind, seen.OrderID, seen.ClientID); err != nil || !found {
			return err
		}
	}
	return store.UpdateOrder(ctx, o.ID, change, at, event, detail)
}

type journalInput struct {
	Tag        string `json:"tag,omitempty" jsonschema:"exact tag, or a prefix ending in * such as T-ARB-*"`
	Strategy   string `json:"strategy,omitempty" jsonschema:"tag prefix before the first dash, such as T; untagged for orders without a tag"`
	Instrument string `json:"instrument,omitempty"`
	State      string `json:"state,omitempty" jsonschema:"open, closed, or an exact state such as filled; default all"`
	Since      string `json:"since,omitempty" jsonschema:"YYYY-MM-DD or RFC 3339 time (UTC), on the creation time"`
	Until      string `json:"until,omitempty" jsonschema:"YYYY-MM-DD (excluded) or RFC 3339 time"`
	Limit      int    `json:"limit,omitempty" jsonschema:"newest first, default 50, at most 500"`
	Detail     bool   `json:"detail,omitempty" jsonschema:"include each order's events and fills"`
	Offline    bool   `json:"offline,omitempty" jsonschema:"read the journal as stored, without syncing with OKX first"`
}

// JournalResult lists journal orders.
type JournalResult struct {
	Demo      bool                `json:"demo_trading,omitempty"`
	Sync      *journal.SyncReport `json:"sync,omitempty"`
	SyncError string              `json:"sync_error,omitempty" jsonschema:"the sync with OKX failed: the journal is shown as stored"`
	Total     int                 `json:"total" jsonschema:"orders matching the filter, before the limit"`
	Hidden    bool                `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	Orders    []journal.OrderView `json:"orders"`
	Labels    string              `json:"labels_hint,omitempty"`
}

type pnlInput struct {
	Strategy string `json:"strategy,omitempty" jsonschema:"one strategy (tag prefix such as T), or all"`
	Since    string `json:"since,omitempty" jsonschema:"YYYY-MM-DD or RFC 3339 time (UTC); gains are dated by their closing fill"`
	Until    string `json:"until,omitempty" jsonschema:"YYYY-MM-DD (excluded) or RFC 3339 time"`
	Detail   bool   `json:"detail,omitempty" jsonschema:"list each sell-first round trip"`
	Offline  bool   `json:"offline,omitempty" jsonschema:"compute from the journal as stored, without syncing with OKX first"`
}

// StrategyPnLResult sums the journal by strategy.
type StrategyPnLResult struct {
	Demo       bool                     `json:"demo_trading,omitempty"`
	AsOf       string                   `json:"as_of"`
	Sync       *journal.SyncReport      `json:"sync,omitempty"`
	SyncError  string                   `json:"sync_error,omitempty" jsonschema:"the sync with OKX failed: results come from the journal as stored"`
	Strategies []journal.StrategyResult `json:"strategies"`
	Budgets    []journal.BudgetView     `json:"budgets,omitempty" jsonschema:"the user's budgets by strategy, applied by the server to Spot buys"`
	BudgetNote string                   `json:"budget_note,omitempty"`
	Method     []string                 `json:"method"`
	Hidden     bool                     `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
}

var pnlMethod = []string{
	"strategy = tag prefix before the first '-'; a label (okx-mcp journal label) overrides the tag given when the order was placed, and an order created by an algo order inherits its tag",
	"sell-first round trip (a buy whose closes names the sale): realized = coins gained (received after the coin fee, less sold) x buy-back price + quote left from the sale's net proceeds, as okx-trading tiers.py",
	"other Spot fills: average cost, fees included; swaps: OKX closing P&L less fees",
	"fills come from OKX's 3-month history and stay in the journal afterwards",
}

func journalWindow(since, until string) (int64, int64, error) {
	var from, to int64
	if s := strings.TrimSpace(since); s != "" {
		t, _, err := parseTradeTime(s)
		if err != nil {
			return 0, 0, fmt.Errorf("since: %w", err)
		}
		from = t.UnixMilli()
	}
	if s := strings.TrimSpace(until); s != "" {
		t, _, err := parseTradeTime(s)
		if err != nil {
			return 0, 0, fmt.Errorf("until: %w", err)
		}
		to = t.UnixMilli()
	}
	if to != 0 && to <= from {
		return 0, 0, errors.New("until must be after since")
	}
	return from, to, nil
}

// pause spaces the requests of a journal sync or comparison.
func (s *service) pause(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(s.opts.pageDelay):
		return nil
	}
}

// syncJournal reads the account's orders and fills from OKX into the
// journal. Only one sync runs at a time in this server.
func (s *service) syncJournal(ctx context.Context, store *datastore.Store, uid string) (journal.SyncReport, error) {
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	opts := journal.SyncOptions{Account: journal.Account(s.opts.Demo, uid), Now: s.opts.Now, Pause: s.pause}
	if root, err := s.riskDir(); err == nil {
		closes, err := journal.ReadClosesLedger(journal.ClosesLedger(root, s.opts.Demo, uid))
		if err != nil {
			return journal.SyncReport{}, err
		}
		opts.Closes = closes
	}
	return journal.Sync(ctx, store, s.ex, opts)
}

// openJournal checks the key, opens the store and syncs unless offline.
func (s *service) openJournal(ctx context.Context, offline bool) (*datastore.Store, string, *journal.SyncReport, string, error) {
	cfg, err := s.requireKey(ctx)
	if err != nil {
		return nil, "", nil, "", err
	}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, "", nil, "", err
	}
	if offline {
		return store, cfg.UID, nil, "", nil
	}
	report, err := s.syncJournal(ctx, store, cfg.UID)
	if err != nil {
		if ctx.Err() != nil {
			return nil, "", nil, "", ctx.Err()
		}
		return store, cfg.UID, nil, err.Error(), nil
	}
	return store, cfg.UID, &report, "", nil
}

func (s *service) getOrderJournal(ctx context.Context, _ *mcp.CallToolRequest, in journalInput) (*mcp.CallToolResult, JournalResult, error) {
	var zero JournalResult
	from, to, err := journalWindow(in.Since, in.Until)
	if err != nil {
		return nil, zero, err
	}
	limit := in.Limit
	switch {
	case limit == 0:
		limit = 50
	case limit < 0 || limit > 500:
		return nil, zero, errors.New("limit must be between 1 and 500")
	}
	state := strings.ToLower(strings.TrimSpace(in.State))
	store, uid, report, syncErr, err := s.openJournal(ctx, in.Offline)
	if err != nil {
		return nil, zero, err
	}
	f := journal.Filter{Tag: strings.TrimSpace(in.Tag), Strategy: strings.TrimSpace(in.Strategy), Instrument: strings.ToUpper(strings.TrimSpace(in.Instrument)),
		State: state, From: from, To: to, Limit: limit}
	orders, total, err := journal.Select(ctx, store, journal.Account(s.opts.Demo, uid), f, in.Detail)
	if err != nil {
		return nil, zero, err
	}
	out := JournalResult{Demo: s.opts.Demo, Sync: report, SyncError: syncErr, Total: total, Orders: orders}
	if out.Orders == nil {
		out.Orders = []journal.OrderView{}
	}
	if s.opts.HideAmounts {
		out.Hidden = true
		for i := range out.Orders {
			out.Orders[i].HideAmounts()
		}
	}
	for _, o := range orders {
		if o.Strategy == journal.Untagged {
			out.Labels = "orders placed without a tag can be tagged in the journal only, never on OKX, with: okx-mcp journal label -file labels.jsonl"
			break
		}
	}
	return nil, out, nil
}

func (s *service) getStrategyPnL(ctx context.Context, _ *mcp.CallToolRequest, in pnlInput) (*mcp.CallToolResult, StrategyPnLResult, error) {
	var zero StrategyPnLResult
	from, to, err := journalWindow(in.Since, in.Until)
	if err != nil {
		return nil, zero, err
	}
	store, uid, report, syncErr, err := s.openJournal(ctx, in.Offline)
	if err != nil {
		return nil, zero, err
	}
	results, err := journal.Results(ctx, store, journal.Account(s.opts.Demo, uid),
		journal.PnLOptions{From: from, To: to, Strategy: strings.TrimSpace(in.Strategy), Detail: in.Detail})
	if err != nil {
		return nil, zero, err
	}
	if results == nil {
		results = []journal.StrategyResult{}
	}
	out := StrategyPnLResult{Demo: s.opts.Demo, AsOf: s.opts.Now().UTC().Format(time.RFC3339), Sync: report, SyncError: syncErr,
		Strategies: results, Method: pnlMethod, Hidden: s.opts.HideAmounts}
	if s.opts.BudgetsFile != "" {
		out.Budgets, err = s.budgetViews(ctx, store, uid)
		if err != nil {
			out.BudgetNote = err.Error()
		}
	}
	if out.Hidden {
		for i := range out.Strategies {
			out.Strategies[i].HideAmounts()
		}
	}
	return nil, out, nil
}

func registerJournalTools(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_order_journal",
		Description: "List the local order journal: orders placed through this server with their tag, plan reason, closes link, " +
			"state changes and fills, plus orders seen on OKX. Syncs with OKX first (read-only requests) unless offline. " +
			"Filter by tag (T-ARB-* for a prefix), strategy, instrument, state and period. Never changes the account.",
		Annotations: annotations("Order journal"),
	}, s.getOrderJournal)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_strategy_pnl",
		Description: "Results by strategy (tag prefix) from the order journal: realized USDT net of fees, fees, coins gained by " +
			"sell-first round trips, round trips, and what is still open (inventory at cost, sales awaiting buy-back, open orders). " +
			"Syncs with OKX first (read-only requests) unless offline. Never changes the account.",
		Annotations: annotations("Results by strategy"),
	}, s.getStrategyPnL)
}
