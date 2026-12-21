package journal

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

// Expected is an order the caller believes open, such as one listed in its
// own state file.
type Expected struct {
	Kind         string `json:"kind,omitempty" jsonschema:"order (default) or algo"`
	OrderID      string `json:"order_id,omitempty" jsonschema:"OKX order ID, or algo ID for an algo order"`
	ClientID     string `json:"client_order_id,omitempty" jsonschema:"client order ID, when the OKX ID is not known"`
	Instrument   string `json:"instrument" jsonschema:"such as ARB-USDT"`
	Side         string `json:"side,omitempty" jsonschema:"buy or sell"`
	Price        string `json:"price,omitempty"`
	TriggerPrice string `json:"trigger_price,omitempty"`
	TakeProfit   string `json:"take_profit_trigger,omitempty" jsonschema:"take-profit trigger of a TP/SL or OCO algo order"`
	StopLoss     string `json:"stop_loss_trigger,omitempty" jsonschema:"stop-loss trigger of a TP/SL or OCO algo order"`
	Size         string `json:"size,omitempty" jsonschema:"total size, in the order's own unit"`
	Filled       string `json:"filled,omitempty" jsonschema:"quantity already filled"`
	State        string `json:"state,omitempty" jsonschema:"live or partially_filled; empty means any open state"`
	Tag          string `json:"tag,omitempty"`
}

// MaxExpected bounds an expected list.
const MaxExpected = 1000

var (
	clientID = regexp.MustCompile(`^[A-Za-z0-9]{1,32}$`)
	decimal  = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)
)

// ParseExpected checks an expected list and turns it into journal rows.
func ParseExpected(list []Expected) ([]datastore.JournalOrder, error) {
	if len(list) > MaxExpected {
		return nil, fmt.Errorf("at most %d expected orders", MaxExpected)
	}
	out := make([]datastore.JournalOrder, 0, len(list))
	seen := map[string]bool{}
	for i, e := range list {
		n := i + 1
		kind := strings.ToLower(strings.TrimSpace(e.Kind))
		if kind == "" {
			kind = "order"
		}
		row := datastore.JournalOrder{Kind: kind, OrderID: strings.TrimSpace(e.OrderID), ClientID: strings.TrimSpace(e.ClientID),
			Instrument: strings.ToUpper(strings.TrimSpace(e.Instrument)), Side: strings.ToLower(strings.TrimSpace(e.Side)),
			Price: strings.TrimSpace(e.Price), TriggerPrice: strings.TrimSpace(e.TriggerPrice), Size: strings.TrimSpace(e.Size),
			TPTrigger: strings.TrimSpace(e.TakeProfit), SLTrigger: strings.TrimSpace(e.StopLoss),
			Filled: strings.TrimSpace(e.Filled), State: strings.ToLower(strings.TrimSpace(e.State))}
		tag, _, err := ParseTag(e.Tag)
		switch {
		case err != nil:
			return nil, fmt.Errorf("expected order %d: %w", n, err)
		case kind != "order" && kind != "algo":
			return nil, fmt.Errorf("expected order %d: kind must be order or algo", n)
		case row.OrderID == "" && row.ClientID == "":
			return nil, fmt.Errorf("expected order %d: give order_id or client_order_id", n)
		case row.OrderID != "" && !ValidOrderID(row.OrderID):
			return nil, fmt.Errorf("expected order %d: order_id must be an OKX order or algo ID", n)
		case row.ClientID != "" && !clientID.MatchString(row.ClientID):
			return nil, fmt.Errorf("expected order %d: client_order_id must be 1 to 32 letters or digits", n)
		case row.Instrument == "" || len(row.Instrument) > 40:
			return nil, fmt.Errorf("expected order %d: instrument is required", n)
		case row.Side != "" && row.Side != "buy" && row.Side != "sell":
			return nil, fmt.Errorf("expected order %d: side must be buy or sell", n)
		case row.State != "" && !IsOpen(row.State):
			return nil, fmt.Errorf("expected order %d: state must be an open state such as live or partially_filled", n)
		}
		for name, v := range map[string]string{"price": row.Price, "trigger_price": row.TriggerPrice, "take_profit_trigger": row.TPTrigger,
			"stop_loss_trigger": row.SLTrigger, "size": row.Size, "filled": row.Filled} {
			if v == "" {
				continue
			}
			if !decimal.MatchString(v) {
				return nil, fmt.Errorf("expected order %d: %s must be a non-negative decimal such as 0.25", n, name)
			}
		}
		for _, key := range []string{"id/" + row.OrderID, "client/" + row.ClientID} {
			if strings.HasSuffix(key, "/") {
				continue
			}
			if seen[key] {
				return nil, fmt.Errorf("expected order %d: listed twice", n)
			}
			seen[key] = true
		}
		row.Tag = tag
		out = append(out, row)
	}
	return out, nil
}

// ReconcileOptions configures one comparison.
type ReconcileOptions struct {
	Account string
	// Expected lists the orders believed open; nil takes the journal's.
	Expected []datastore.JournalOrder
	// FillsSince starts the check of fills against the journal; zero
	// means 7 days before Now.
	FillsSince time.Time
	Now        func() time.Time
	Pause      func(context.Context) error
	// MaxPages bounds each listing; 0 means 20 pages.
	MaxPages int
	pageSize int
}

// OrderRef describes an order on one side of the comparison.
type OrderRef struct {
	Kind         string `json:"kind" jsonschema:"order or algo"`
	OrderID      string `json:"order_id,omitempty"`
	ClientID     string `json:"client_order_id,omitempty"`
	Instrument   string `json:"instrument"`
	Side         string `json:"side,omitempty"`
	OrdType      string `json:"order_type,omitempty"`
	Price        string `json:"price,omitempty"`
	TriggerPrice string `json:"trigger_price,omitempty"`
	TakeProfit   string `json:"take_profit_trigger,omitempty"`
	StopLoss     string `json:"stop_loss_trigger,omitempty"`
	Size         string `json:"size,omitempty"`
	Filled       string `json:"filled,omitempty"`
	State        string `json:"state,omitempty"`
	Tag          string `json:"tag,omitempty"`
	Created      string `json:"created,omitempty"`
}

// Missing is an expected order that OKX no longer lists as open.
type Missing struct {
	Expected     OrderRef `json:"expected"`
	OKXState     string   `json:"okx_state" jsonschema:"OKX's state of the order: filled, canceled or mmp_canceled; for an algo order triggered (an order names it) or not_pending (triggered, canceled or expired); not_found when OKX does not know the order; not_checked past 50 lookups"`
	Filled       string   `json:"filled,omitempty"`
	AveragePrice string   `json:"average_price,omitempty"`
	Updated      string   `json:"updated,omitempty"`
}

// Unexpected is an open order on OKX that the expected list lacks.
type Unexpected struct {
	OrderRef
	Journal string `json:"journal" jsonschema:"not_journaled, or the journal's state of the order"`
	Link    string `json:"link,omitempty" jsonschema:"the journal order this one comes from, if any"`
}

// Linked is an open order missing from the expected list but created by an
// expected order: an attached TP/SL, or an order placed by a triggered
// algo order.
type Linked struct {
	OrderRef
	From string `json:"from"`
}

// FieldDiff is one value that differs.
type FieldDiff struct {
	Field    string `json:"field" jsonschema:"side, price, trigger_price, size, filled or state"`
	Expected string `json:"expected"`
	OKX      string `json:"okx"`
}

// Difference is an expected order found open on OKX with other values.
type Difference struct {
	OKX    OrderRef    `json:"okx"`
	Fields []FieldDiff `json:"fields"`
}

// UnjournaledFill is an execution on OKX that the journal has not recorded.
type UnjournaledFill struct {
	OrderID    string `json:"order_id"`
	ClientID   string `json:"client_order_id,omitempty"`
	Instrument string `json:"instrument"`
	Side       string `json:"side"`
	Price      string `json:"price"`
	Size       string `json:"size"`
	Fee        string `json:"fee,omitempty"`
	FeeCcy     string `json:"fee_currency,omitempty"`
	Time       string `json:"time"`
	OrderKnown bool   `json:"order_known" jsonschema:"the journal holds the order; false for an order placed outside this server and never synced"`
	Tag        string `json:"tag,omitempty"`
}

// ReconcileReport compares the expected open orders with OKX.
type ReconcileReport struct {
	Source           string            `json:"expected_from" jsonschema:"journal (its open orders) or list (the orders given)"`
	InSync           bool              `json:"in_sync" jsonschema:"nothing missing, unexpected, different or unjournaled, and every listing complete"`
	Expected         int               `json:"expected_open"`
	OpenOnOKX        int               `json:"open_on_okx" jsonschema:"regular and algo orders"`
	Matched          int               `json:"matched"`
	InFlight         int               `json:"in_flight,omitempty" jsonschema:"journal orders sent less than 2 minutes ago without OKX's answer, not compared"`
	Missing          []Missing         `json:"missing"`
	Unexpected       []Unexpected      `json:"unexpected"`
	Differences      []Difference      `json:"differences"`
	OpenedByExpected []Linked          `json:"opened_by_expected,omitempty" jsonschema:"open orders created by an expected order (attached TP/SL, triggered algo order)"`
	FillsSince       string            `json:"fills_since"`
	FillsChecked     int               `json:"fills_checked"`
	UnjournaledFills []UnjournaledFill `json:"unjournaled_fills"`
	UnjournaledTotal int               `json:"unjournaled_total" jsonschema:"all unjournaled fills; the list shows the newest 200"`
	Requests         int               `json:"requests"`
	Truncated        bool              `json:"truncated,omitempty" jsonschema:"a listing hit its page limit: the comparison is incomplete"`
	Notes            []string          `json:"notes,omitempty"`
}

const maxListedFills = 200

type reconciler struct {
	ctx      context.Context
	st       *datastore.Store
	ex       Reader
	o        ReconcileOptions
	now      time.Time
	report   ReconcileReport
	entries  []Entry
	byID     map[string]int // journal entry by OKX order or algo ID
	byClient map[string]int // journal entry by kind/client ID
	attached map[string]int // journal order by the client ID of its attached TP/SL
}

func (r *reconciler) call() error {
	if r.report.Requests > 0 && r.o.Pause != nil {
		if err := r.o.Pause(r.ctx); err != nil {
			return err
		}
	}
	r.report.Requests++
	return nil
}

// Reconcile compares the orders expected open (the journal's, or a given
// list) with the open orders on OKX, finds what went missing, what is
// unexpected and what differs, and checks recent OKX fills against the
// journal. It only reads: neither the account nor the journal changes.
func Reconcile(ctx context.Context, st *datastore.Store, ex Reader, o ReconcileOptions) (ReconcileReport, error) {
	if o.Account == "" {
		return ReconcileReport{}, errors.New("journal: unknown account")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.MaxPages <= 0 {
		o.MaxPages = 20
	}
	if o.pageSize <= 0 {
		o.pageSize = okx.PageSize
	}
	r := &reconciler{ctx: ctx, st: st, ex: ex, o: o, now: o.Now(), byID: map[string]int{}, byClient: map[string]int{}, attached: map[string]int{}}
	if r.o.FillsSince.IsZero() {
		r.o.FillsSince = r.now.Add(-7 * 24 * time.Hour)
	}
	if err := r.loadJournal(); err != nil {
		return ReconcileReport{}, err
	}
	expected := r.expected()
	actual, err := r.openOnOKX()
	if err != nil {
		return r.report, err
	}
	if err := r.compare(expected, actual); err != nil {
		return r.report, err
	}
	if err := r.fills(); err != nil {
		return r.report, err
	}
	rep := &r.report
	rep.InSync = len(rep.Missing) == 0 && len(rep.Unexpected) == 0 && len(rep.Differences) == 0 && rep.UnjournaledTotal == 0 && !rep.Truncated
	if rep.Truncated {
		rep.Notes = append(rep.Notes, "a listing hit its page limit: the comparison is incomplete")
	}
	if rep.Source == "journal" && len(r.entries) == 0 {
		rep.Notes = append(rep.Notes, "the journal holds no order for this account yet: fix the journal once (okx-mcp reconcile -fix-journal or okx-mcp journal sync) to start from OKX's state")
	} else if rep.Source == "journal" && !rep.InSync {
		rep.Notes = append(rep.Notes, "fix_journal updates the journal from OKX; it never changes the account")
	}
	return r.report, nil
}

func (r *reconciler) loadJournal() error {
	rows, err := r.st.JournalOrders(r.ctx, r.o.Account, 0, 0)
	if err != nil {
		return err
	}
	labels, err := r.st.Labels(r.ctx, r.o.Account)
	if err != nil {
		return err
	}
	r.entries = Resolve(rows, labels)
	for i, e := range r.entries {
		if e.OrderID != "" {
			r.byID[e.OrderID] = i
		}
		if e.ClientID != "" {
			r.byClient[e.Kind+"/"+e.ClientID] = i
		}
		if e.AttachClientID != "" {
			r.attached[e.AttachClientID] = i
		}
	}
	return nil
}

// known finds the journal entry of an order.
func (r *reconciler) known(o datastore.JournalOrder) (Entry, bool) {
	if i, ok := r.byID[o.OrderID]; ok && o.OrderID != "" {
		return r.entries[i], true
	}
	if i, ok := r.byClient[o.Kind+"/"+o.ClientID]; ok && o.ClientID != "" {
		return r.entries[i], true
	}
	return Entry{}, false
}

// expected returns the orders believed open, with their tags.
func (r *reconciler) expected() []datastore.JournalOrder {
	if r.o.Expected != nil {
		r.report.Source = "list"
		out := make([]datastore.JournalOrder, len(r.o.Expected))
		for i, e := range r.o.Expected {
			if e.Tag == "" {
				if j, ok := r.known(e); ok {
					e.Tag = j.EffectiveTag
				}
			}
			out[i] = e
		}
		r.report.Expected = len(out)
		return out
	}
	r.report.Source = "journal"
	var out []datastore.JournalOrder
	for _, e := range r.entries {
		if !IsOpen(e.State) {
			continue
		}
		if e.OrderID == "" && r.now.Sub(time.UnixMilli(e.CreatedMS)) < inFlight {
			r.report.InFlight++
			continue
		}
		row := e.JournalOrder
		row.Tag = e.EffectiveTag
		if row.Filled == "" {
			row.Filled = "0"
		}
		out = append(out, row)
	}
	r.report.Expected = len(out)
	return out
}

// openOnOKX reads the open regular and algo orders.
func (r *reconciler) openOnOKX() ([]datastore.JournalOrder, error) {
	var out []datastore.JournalOrder
	after, done := "", false
	for page := 0; page < r.o.MaxPages && !done; page++ {
		if err := r.call(); err != nil {
			return nil, err
		}
		list, err := r.ex.PendingOrders(r.ctx, after)
		if err != nil {
			return nil, fmt.Errorf("open orders: %w", err)
		}
		for _, o := range list {
			out = append(out, FromOrder(o))
		}
		if done = len(list) < r.o.pageSize; !done {
			after = list[len(list)-1].OrdID
		}
	}
	r.report.Truncated = r.report.Truncated || !done
	for _, kind := range okx.AlgoOrderTypes {
		after, done := "", false
		for page := 0; page < r.o.MaxPages && !done; page++ {
			if err := r.call(); err != nil {
				return nil, err
			}
			list, err := r.ex.PendingAlgoOrders(r.ctx, kind, after)
			if err != nil {
				return nil, fmt.Errorf("open algo orders: %w", err)
			}
			for _, a := range list {
				out = append(out, FromAlgo(a))
			}
			if done = len(list) < r.o.pageSize; !done {
				after = list[len(list)-1].AlgoID
			}
		}
		r.report.Truncated = r.report.Truncated || !done
	}
	r.report.OpenOnOKX = len(out)
	return out, nil
}

func (r *reconciler) compare(expected, actual []datastore.JournalOrder) error {
	byID, byClient := map[string]int{}, map[string]int{}
	for i, a := range actual {
		if a.OrderID != "" {
			byID[a.OrderID] = i
		}
		if a.ClientID != "" {
			byClient[a.Kind+"/"+a.ClientID] = i
		}
	}
	matched := make([]bool, len(actual))
	var missing []datastore.JournalOrder
	for _, e := range expected {
		i, ok := byID[e.OrderID]
		if !ok || e.OrderID == "" {
			i, ok = byClient[e.Kind+"/"+e.ClientID]
			ok = ok && e.ClientID != ""
		}
		if !ok || matched[i] {
			missing = append(missing, e)
			continue
		}
		matched[i] = true
		r.report.Matched++
		if fields := diff(e, actual[i]); len(fields) > 0 {
			r.report.Differences = append(r.report.Differences, Difference{OKX: r.ref(actual[i], e.Tag), Fields: fields})
		}
	}
	for i, a := range actual {
		if matched[i] {
			continue
		}
		link, fromExpected := r.link(a, expected)
		ref := r.ref(a, "")
		if fromExpected {
			r.report.OpenedByExpected = append(r.report.OpenedByExpected, Linked{OrderRef: ref, From: link})
			continue
		}
		state := "not_journaled"
		if j, ok := r.known(a); ok {
			state = j.State
		}
		r.report.Unexpected = append(r.report.Unexpected, Unexpected{OrderRef: ref, Journal: state, Link: link})
	}
	return r.settle(missing, actual)
}

// link names the journal order an open order comes from, and whether that
// order is expected (always so when the journal is the expected side).
func (r *reconciler) link(a datastore.JournalOrder, expected []datastore.JournalOrder) (string, bool) {
	isExpected := func(o datastore.JournalOrder) bool {
		if r.report.Source == "journal" {
			return true
		}
		for _, e := range expected {
			if e.OrderID != "" && e.OrderID == o.OrderID || e.ClientID != "" && e.Kind == o.Kind && e.ClientID == o.ClientID {
				return true
			}
		}
		return false
	}
	if a.Kind == "algo" && a.ClientID != "" {
		if i, ok := r.attached[a.ClientID]; ok {
			p := r.entries[i]
			return "TP/SL attached to order " + firstNonEmpty(p.OrderID, p.ClientID), isExpected(p.JournalOrder)
		}
	}
	if a.Kind == "order" && (a.ParentAlgoID != "" || a.ParentAlgoClientID != "") {
		parent := datastore.JournalOrder{Kind: "algo", OrderID: a.ParentAlgoID, ClientID: a.ParentAlgoClientID}
		name := "placed by algo order " + firstNonEmpty(a.ParentAlgoID, a.ParentAlgoClientID)
		if p, ok := r.known(parent); ok {
			return name, isExpected(p.JournalOrder)
		}
		if p, ok := r.attached[a.ParentAlgoClientID]; ok && a.ParentAlgoClientID != "" {
			return "placed by the TP/SL attached to order " + firstNonEmpty(r.entries[p].OrderID, r.entries[p].ClientID), isExpected(r.entries[p].JournalOrder)
		}
		return name, isExpected(parent)
	}
	return "", false
}

// diff lists the values of an expected order that OKX shows otherwise.
func diff(e, a datastore.JournalOrder) []FieldDiff {
	var out []FieldDiff
	if e.Side != "" && e.Side != a.Side {
		out = append(out, FieldDiff{"side", e.Side, a.Side})
	}
	for _, f := range []struct{ name, want, got string }{
		{"price", e.Price, a.Price}, {"trigger_price", e.TriggerPrice, a.TriggerPrice}, {"take_profit_trigger", e.TPTrigger, a.TPTrigger},
		{"stop_loss_trigger", e.SLTrigger, a.SLTrigger}, {"size", e.Size, a.Size}, {"filled", e.Filled, a.Filled},
	} {
		want, got := price(f.want), price(f.got)
		if want == "" || f.name == "trigger_price" && a.OrdType == "move_order_stop" {
			continue // a trailing stop's trigger follows the market
		}
		if (f.name == "take_profit_trigger" || f.name == "stop_loss_trigger") && a.Kind != "algo" {
			continue // a TP/SL attached to a regular order is not compared
		}
		if f.name == "filled" && got == "" {
			got = "0"
		}
		w, wok := ratOK(want)
		g, gok := ratOK(got)
		if !wok || !gok || w.Cmp(g) != 0 {
			out = append(out, FieldDiff{f.name, f.want, f.got})
		}
	}
	if e.State != "" && e.State != "pending" && e.State != a.State {
		out = append(out, FieldDiff{"state", e.State, a.State})
	}
	return out
}

func ratOK(s string) (*big.Rat, bool) {
	return new(big.Rat).SetString(strings.TrimSpace(s))
}

// price drops OKX's -1, which means a market price.
func price(s string) string {
	if s = strings.TrimSpace(s); s == "-1" {
		return ""
	}
	return s
}

func (r *reconciler) ref(o datastore.JournalOrder, tag string) OrderRef {
	if tag == "" {
		if j, ok := r.known(o); ok {
			tag = j.EffectiveTag
		}
	}
	if tag == "" {
		tag = firstNonEmpty(o.Tag, o.OKXTag)
	}
	return OrderRef{Kind: o.Kind, OrderID: o.OrderID, ClientID: o.ClientID, Instrument: o.Instrument, Side: o.Side, OrdType: o.OrdType,
		Price: price(o.Price), TriggerPrice: o.TriggerPrice, TakeProfit: o.TPTrigger, StopLoss: o.SLTrigger, Size: o.Size, Filled: nonZero(o.Filled), State: o.State, Tag: tag, Created: at(o.CreatedMS)}
}

// settle asks OKX what became of the missing orders.
func (r *reconciler) settle(missing, actual []datastore.JournalOrder) error {
	parents := map[string]bool{}
	note := func(o datastore.JournalOrder) {
		if o.ParentAlgoID != "" {
			parents[o.ParentAlgoID] = true
		}
		if o.ParentAlgoClientID != "" {
			parents[o.ParentAlgoClientID] = true
		}
	}
	for _, e := range r.entries {
		note(e.JournalOrder)
	}
	for _, a := range actual {
		note(a)
	}
	lookups := 0
	for _, e := range missing {
		m := Missing{Expected: r.ref(e, e.Tag)}
		switch {
		case e.Kind == "algo":
			m.OKXState = "not_pending"
			if parents[e.OrderID] && e.OrderID != "" || parents[e.ClientID] && e.ClientID != "" {
				m.OKXState = "triggered"
			}
		case lookups >= maxLookups:
			m.OKXState = "not_checked"
			r.report.Truncated = true
		default:
			lookups++
			if err := r.call(); err != nil {
				return err
			}
			got, err := r.ex.OrderDetails(r.ctx, e.Instrument, e.OrderID, e.ClientID)
			var api *okx.APIError
			switch {
			case errors.As(err, &api) && api.Code == "51603":
				m.OKXState = "not_found"
			case err != nil:
				if r.ctx.Err() != nil {
					return r.ctx.Err()
				}
				m.OKXState = "not_checked"
				r.report.Notes = append(r.report.Notes, fmt.Sprintf("order %s: %v", firstNonEmpty(e.OrderID, e.ClientID), err))
			default:
				m.OKXState, m.Filled, m.AveragePrice, m.Updated = got.State, nonZero(string(got.AccFillSz)), nonZero(string(got.AvgPx)), at(ms(got.UTime))
				if m.Expected.OrderID == "" {
					m.Expected.OrderID = got.OrdID
				}
			}
		}
		r.report.Missing = append(r.report.Missing, m)
	}
	return nil
}

// fills reads OKX executions since FillsSince, newest first, and lists those
// the journal has not recorded.
func (r *reconciler) fills() error {
	r.report.FillsSince = r.o.FillsSince.UTC().Format(time.RFC3339)
	for _, market := range Markets {
		after, done := "", false
		for page := 0; page < r.o.MaxPages && !done; page++ {
			if err := r.call(); err != nil {
				return err
			}
			list, err := r.ex.Fills(r.ctx, okx.FillQuery{InstType: market, Begin: r.o.FillsSince, After: after})
			if err != nil {
				return fmt.Errorf("fills: %w", err)
			}
			for _, f := range list {
				if f.BillID == "" {
					continue
				}
				r.report.FillsChecked++
				known, err := r.st.HasFill(r.ctx, r.o.Account, f.BillID)
				if err != nil {
					return err
				}
				if known {
					continue
				}
				r.report.UnjournaledTotal++
				if len(r.report.UnjournaledFills) >= maxListedFills {
					continue
				}
				j := FromFill(f)
				u := UnjournaledFill{OrderID: j.OrderID, ClientID: j.ClientID, Instrument: j.Instrument, Side: j.Side, Price: j.Price,
					Size: j.Size, Fee: j.Fee, FeeCcy: j.FeeCcy, Time: at(j.TsMS), Tag: j.OKXTag}
				if e, ok := r.known(datastore.JournalOrder{Kind: "order", OrderID: j.OrderID, ClientID: j.ClientID}); ok {
					u.OrderKnown, u.Tag = true, firstNonEmpty(e.EffectiveTag, u.Tag)
				}
				r.report.UnjournaledFills = append(r.report.UnjournaledFills, u)
			}
			if done = len(list) < r.o.pageSize; !done {
				after = list[len(list)-1].BillID
			}
		}
		r.report.Truncated = r.report.Truncated || !done
	}
	return nil
}
