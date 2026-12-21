package journal

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

// Reader is what a sync reads from OKX. Every call is a signed GET.
type Reader interface {
	PendingOrders(ctx context.Context, after string) ([]okx.Order, error)
	PendingAlgoOrders(ctx context.Context, ordType, after string) ([]okx.AlgoOrder, error)
	OrderHistory(ctx context.Context, q okx.OrderHistoryQuery) ([]okx.Order, error)
	OrderDetails(ctx context.Context, instID, ordID, clOrdID string) (okx.Order, error)
	Fills(ctx context.Context, q okx.FillQuery) ([]okx.Fill, error)
}

// Markets are the instrument types the journal follows.
var Markets = []string{okx.InstSpot, okx.InstSwap}

const (
	historyDepth = 90 * 24 * time.Hour // OKX keeps completed orders and fills 3 months
	overlap      = 24 * time.Hour
	inFlight     = 2 * time.Minute // an order just sent that OKX may not list yet
	maxLookups   = 50              // order detail reads per sync
)

// SyncOptions configures one sync.
type SyncOptions struct {
	Account string
	// Closes maps client IDs of closing buys to their sales (S02 ledger).
	Closes map[string]string
	Now    func() time.Time
	// Pause runs between requests to stay inside OKX's rate limits.
	Pause func(context.Context) error
	// MaxPages bounds each listing; 0 means 100 pages.
	MaxPages int
	pageSize int
}

// SyncReport tells what one sync read and changed.
type SyncReport struct {
	Requests      int      `json:"requests"`
	OrdersAdded   int      `json:"orders_added"`
	OrdersChanged int      `json:"orders_changed"`
	FillsAdded    int      `json:"fills_added"`
	Unresolved    []string `json:"unresolved,omitempty" jsonschema:"orders whose final state OKX did not give; reconcile checks them"`
	Truncated     bool     `json:"truncated,omitempty" jsonschema:"a listing hit its page limit; the next sync continues"`
}

type syncer struct {
	ctx    context.Context
	st     *datastore.Store
	ex     Reader
	o      SyncOptions
	now    time.Time
	report SyncReport
	seen   map[string]bool // kind/order ID observed open or completed this sync
}

func (s *syncer) call() error {
	if s.report.Requests > 0 && s.o.Pause != nil {
		if err := s.o.Pause(s.ctx); err != nil {
			return err
		}
	}
	s.report.Requests++
	return nil
}

func (s *syncer) observe(o datastore.JournalOrder) error {
	if o.OrderID == "" && o.ClientID == "" {
		return nil
	}
	if sale, ok := s.o.Closes[o.ClientID]; ok && o.ClientID != "" {
		o.Closes = sale
	}
	added, changed, err := s.st.ObserveOrder(s.ctx, s.o.Account, o, s.now.UnixMilli())
	if err != nil {
		return err
	}
	if added {
		s.report.OrdersAdded++
	} else if changed {
		s.report.OrdersChanged++
	}
	s.seen[o.Kind+"/"+o.OrderID] = true
	return nil
}

// Sync reads open orders, completed orders and executions from OKX into the
// journal, then asks OKX for the final state of journal orders that no
// listing showed. It never changes the account.
func Sync(ctx context.Context, st *datastore.Store, ex Reader, o SyncOptions) (SyncReport, error) {
	if o.Account == "" {
		return SyncReport{}, errors.New("journal: unknown account")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MaxPages <= 0 {
		o.MaxPages = 100
	}
	if o.pageSize <= 0 {
		o.pageSize = okx.PageSize
	}
	s := &syncer{ctx: ctx, st: st, ex: ex, o: o, now: o.Now(), seen: map[string]bool{}}
	steps := []func() error{s.pending, s.pendingAlgos, s.history, s.fills, s.closes, s.lookups}
	for _, step := range steps {
		if err := step(); err != nil {
			return s.report, err
		}
	}
	return s.report, nil
}

func (s *syncer) pending() error {
	after := ""
	for page := 0; page < s.o.MaxPages; page++ {
		if err := s.call(); err != nil {
			return err
		}
		list, err := s.ex.PendingOrders(s.ctx, after)
		if err != nil {
			return fmt.Errorf("open orders: %w", err)
		}
		for _, o := range list {
			if err := s.observe(FromOrder(o)); err != nil {
				return err
			}
		}
		if len(list) < s.o.pageSize {
			return nil
		}
		after = list[len(list)-1].OrdID
	}
	s.report.Truncated = true
	return nil
}

func (s *syncer) pendingAlgos() error {
	for _, kind := range okx.AlgoOrderTypes {
		after, done := "", false
		for page := 0; page < s.o.MaxPages && !done; page++ {
			if err := s.call(); err != nil {
				return err
			}
			list, err := s.ex.PendingAlgoOrders(s.ctx, kind, after)
			if err != nil {
				return fmt.Errorf("open algo orders: %w", err)
			}
			for _, a := range list {
				if err := s.observe(FromAlgo(a)); err != nil {
					return err
				}
			}
			done = len(list) < s.o.pageSize
			if !done {
				after = list[len(list)-1].AlgoID
			}
		}
		if !done {
			s.report.Truncated = true
		}
	}
	return nil
}

func (s *syncer) metaKey(what, market string) string {
	return "journal:" + what + ":" + s.o.Account + ":" + market
}

// history reads completed orders created since the oldest order the journal
// still holds open, and at least since a day before the newest one seen.
func (s *syncer) history() error {
	orders, err := s.st.JournalOrders(s.ctx, s.o.Account, 0, 0)
	if err != nil {
		return err
	}
	floor := s.now.Add(-historyDepth).UnixMilli()
	for _, market := range Markets {
		var begin int64
		if v, ok, err := s.st.Meta(s.ctx, s.metaKey("history", market)); err != nil {
			return err
		} else if ok {
			newest, _ := strconv.ParseInt(v, 10, 64)
			begin = newest - overlap.Milliseconds()
			for _, o := range orders {
				if o.Kind == "order" && IsOpen(o.State) && (o.InstType == market || o.InstType == "") && o.CreatedMS > 0 && o.CreatedMS < begin {
					begin = o.CreatedMS - overlap.Milliseconds()
				}
			}
		}
		if begin < floor {
			begin = 0
		}
		newest, after, done := int64(0), "", false
		for page := 0; page < s.o.MaxPages && !done; page++ {
			if err := s.call(); err != nil {
				return err
			}
			q := okx.OrderHistoryQuery{InstType: market, After: after}
			if begin > 0 {
				q.Begin = time.UnixMilli(begin)
			}
			list, err := s.ex.OrderHistory(s.ctx, q)
			if err != nil {
				return fmt.Errorf("order history: %w", err)
			}
			for _, o := range list {
				if err := s.observe(FromOrder(o)); err != nil {
					return err
				}
				if c := ms(o.CTime); c > newest {
					newest = c
				}
			}
			done = len(list) < s.o.pageSize
			if !done {
				after = list[len(list)-1].OrdID
			}
		}
		if !done {
			s.report.Truncated = true
		}
		if newest > 0 {
			if err := s.st.SetMeta(s.ctx, s.metaKey("history", market), strconv.FormatInt(newest, 10)); err != nil {
				return err
			}
		}
	}
	return nil
}

// fills reads executions newest first until one already stored. A listing
// cut by its page limit resumes from its oldest execution next time.
func (s *syncer) fills() error {
	for _, market := range Markets {
		resumeKey := s.metaKey("fills-resume", market)
		resume, _, err := s.st.Meta(s.ctx, resumeKey)
		if err != nil {
			return err
		}
		starts := []string{""}
		if resume != "" {
			starts = append(starts, resume)
		}
		next := ""
		for _, start := range starts {
			batch, oldest, complete, err := s.readFills(market, start)
			if err != nil {
				return err
			}
			n, err := s.st.PutFills(s.ctx, s.o.Account, batch)
			if err != nil {
				return err
			}
			s.report.FillsAdded += n
			if !complete {
				s.report.Truncated = true
				if start == "" || next == "" {
					next = oldest
				}
			}
		}
		if next != resume {
			if err := s.st.SetMeta(s.ctx, resumeKey, next); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *syncer) readFills(market, after string) (batch []datastore.JournalFill, oldest string, complete bool, err error) {
	for page := 0; page < s.o.MaxPages; page++ {
		if err := s.call(); err != nil {
			return nil, "", false, err
		}
		list, err := s.ex.Fills(s.ctx, okx.FillQuery{InstType: market, After: after})
		if err != nil {
			return nil, "", false, fmt.Errorf("fills: %w", err)
		}
		for _, f := range list {
			known, err := s.st.HasFill(s.ctx, s.o.Account, f.BillID)
			if err != nil {
				return nil, "", false, err
			}
			if known {
				return batch, "", true, nil
			}
			if f.BillID != "" && f.OrdID != "" && f.InstID != "" {
				batch = append(batch, FromFill(f))
			}
		}
		if len(list) < s.o.pageSize {
			return batch, "", true, nil
		}
		after = list[len(list)-1].BillID
	}
	return batch, after, false, nil
}

// closes links closing buys recorded in the S02 ledger to their sales.
func (s *syncer) closes() error {
	if len(s.o.Closes) == 0 {
		return nil
	}
	orders, err := s.st.JournalOrders(s.ctx, s.o.Account, 0, 0)
	if err != nil {
		return err
	}
	for _, o := range orders {
		if sale, ok := s.o.Closes[o.ClientID]; ok && o.Closes == "" {
			o.Closes = sale
			if _, _, err := s.st.ObserveOrder(s.ctx, s.o.Account, o, s.now.UnixMilli()); err != nil {
				return err
			}
		}
	}
	return nil
}

// lookups settles journal orders still open that no listing showed: a
// regular order is read by ID; an algo order no longer pending has
// triggered (an order names it) or ended.
func (s *syncer) lookups() error {
	orders, err := s.st.JournalOrders(s.ctx, s.o.Account, 0, 0)
	if err != nil {
		return err
	}
	parents := map[string]bool{}
	for _, o := range orders {
		if o.ParentAlgoID != "" {
			parents[o.ParentAlgoID] = true
		}
		if o.ParentAlgoClientID != "" {
			parents[o.ParentAlgoClientID] = true
		}
	}
	at := s.now.UnixMilli()
	young := func(o datastore.JournalOrder) bool { return s.now.Sub(time.UnixMilli(o.CreatedMS)) < inFlight }
	lookups := 0
	for _, o := range orders {
		if !IsOpen(o.State) || s.seen[o.Kind+"/"+o.OrderID] && o.OrderID != "" {
			continue
		}
		if o.Kind == "algo" {
			switch {
			case parents[o.OrderID] && o.OrderID != "" || parents[o.ClientID] && o.ClientID != "":
				err = s.st.UpdateOrder(s.ctx, o.ID, datastore.OrderChange{State: "triggered"}, at, "state", o.State+" -> triggered")
			case o.OrderID != "":
				err = s.st.UpdateOrder(s.ctx, o.ID, datastore.OrderChange{State: "ended"}, at, "state", o.State+" -> ended (no longer pending: triggered, canceled or expired)")
			case !young(o):
				err = s.st.UpdateOrder(s.ctx, o.ID, datastore.OrderChange{State: "unknown"}, at, "state", o.State+" -> unknown (no acknowledgement and not pending)")
				s.report.Unresolved = append(s.report.Unresolved, o.ClientID)
			}
			if err != nil {
				return err
			}
			continue
		}
		if young(o) && o.OrderID == "" {
			continue
		}
		if lookups >= maxLookups {
			s.report.Truncated = true
			continue
		}
		lookups++
		if err := s.call(); err != nil {
			return err
		}
		got, err := s.ex.OrderDetails(s.ctx, o.Instrument, o.OrderID, o.ClientID)
		var api *okx.APIError
		switch {
		case errors.As(err, &api) && api.Code == "51603":
			state := "unknown"
			if o.OrderID == "" {
				state = "not_placed"
			} else {
				s.report.Unresolved = append(s.report.Unresolved, o.OrderID)
			}
			if err := s.st.UpdateOrder(s.ctx, o.ID, datastore.OrderChange{State: state}, at, "state", o.State+" -> "+state+" (OKX does not know the order)"); err != nil {
				return err
			}
		case err != nil:
			s.report.Unresolved = append(s.report.Unresolved, firstNonEmpty(o.OrderID, o.ClientID))
		default:
			if err := s.observe(FromOrder(got)); err != nil {
				return err
			}
		}
	}
	return nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
