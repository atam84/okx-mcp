package mcpserver

import (
	"context"
	"fmt"
	"math/big"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/okx"
)

// budgetBuy is one Spot buy for the budget check (PL-14). For an amendment,
// orderID names the journal order whose tag applies; what an amendment adds
// needs a plan, even to a buy-back, so it is always a new buy.
type budgetBuy struct {
	tag     string
	closes  bool
	value   *big.Rat
	orderID string
}

func noRelease() {}

// checkBudgets applies the user's budgets to Spot buys. On success it keeps
// the budget lock until release is called, after the buy was sent, so that
// two buys never pass on the same room. Without a budgets file it does
// nothing.
func (s *service) checkBudgets(ctx context.Context, uid string, buys []budgetBuy) (release func(), err error) {
	if s.opts.BudgetsFile == "" || len(buys) == 0 {
		return noRelease, nil
	}
	s.budgetMu.Lock()
	defer func() {
		if err != nil {
			s.budgetMu.Unlock()
		}
	}()
	budgets, err := journal.LoadBudgets(s.opts.BudgetsFile)
	if err != nil {
		return nil, fmt.Errorf("strategy budget unavailable, nothing was sent: %v", err)
	}
	if budgets.Empty() {
		s.budgetMu.Unlock()
		return noRelease, nil
	}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, fmt.Errorf("strategy budget unavailable, nothing was sent: %v", err)
	}
	entries, use, err := s.budgetUse(ctx, store, uid, budgets)
	if err != nil {
		return nil, fmt.Errorf("strategy budget unavailable, nothing was sent: %v", err)
	}
	checks := make([]journal.Buy, len(buys))
	for i, b := range buys {
		checks[i] = journal.Buy{Strategy: journal.Strategy(b.tag), FollowUp: b.closes, ValueUSDT: b.value}
		if b.orderID == "" {
			continue
		}
		for _, e := range entries {
			if e.Kind == "order" && e.OrderID == b.orderID {
				checks[i].Strategy = e.Strategy
				break
			}
		}
	}
	if err := budgets.Check(use, checks, s.opts.HideAmounts); err != nil {
		return nil, err
	}
	return s.budgetMu.Unlock, nil
}

func (s *service) budgetUse(ctx context.Context, store *datastore.Store, uid string, budgets journal.Budgets) ([]journal.Entry, map[string]*journal.Use, error) {
	account := journal.Account(s.opts.Demo, uid)
	orders, err := store.JournalOrders(ctx, account, 0, 0)
	if err != nil {
		return nil, nil, err
	}
	labels, err := store.Labels(ctx, account)
	if err != nil {
		return nil, nil, err
	}
	fills, err := store.JournalFills(ctx, account, 0, 0)
	if err != nil {
		return nil, nil, err
	}
	entries := journal.Resolve(orders, labels)
	return entries, budgets.BudgetUse(entries, fills, labels, s.opts.Now()), nil
}

// budgetViews shows the budgets and their use for get_strategy_pnl.
func (s *service) budgetViews(ctx context.Context, store *datastore.Store, uid string) ([]journal.BudgetView, error) {
	budgets, err := journal.LoadBudgets(s.opts.BudgetsFile)
	if err != nil {
		return nil, err
	}
	_, use, err := s.budgetUse(ctx, store, uid, budgets)
	if err != nil {
		return nil, err
	}
	return budgets.Views(use, s.opts.HideAmounts), nil
}

// spotBuy reports whether a prepared order is a Spot buy.
func (o preparedOrder) spotBuy() bool {
	return o.inst.InstType == okx.InstSpot && o.request.Side == "buy"
}
