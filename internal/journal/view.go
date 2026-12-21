package journal

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
)

// Filter selects journal orders. Times bound the creation, in milliseconds.
type Filter struct {
	Tag        string // exact tag; a trailing * matches a prefix
	Strategy   string
	Instrument string
	State      string // open, closed or an exact state
	From       int64
	To         int64
	Limit      int
}

// EventView is one recorded change of an order.
type EventView struct {
	At     string `json:"at"`
	Event  string `json:"event"`
	Detail string `json:"detail,omitempty"`
}

// FillView is one execution of an order.
type FillView struct {
	At       string `json:"at"`
	Price    string `json:"price"`
	Size     string `json:"size"`
	Fee      string `json:"fee" jsonschema:"negative when charged, positive for a rebate"`
	FeeCcy   string `json:"fee_currency"`
	PnL      string `json:"pnl,omitempty"`
	ExecType string `json:"exec_type,omitempty" jsonschema:"T taker or M maker"`
}

// OrderView is one journal order as the tools and the terminal show it.
type OrderView struct {
	Kind           string         `json:"kind" jsonschema:"order, or algo for a trigger, trailing stop or TP/SL"`
	OrderID        string         `json:"order_id,omitempty"`
	ClientOrderID  string         `json:"client_order_id,omitempty"`
	Instrument     string         `json:"instrument"`
	InstrumentType string         `json:"instrument_type,omitempty"`
	Tag            string         `json:"tag,omitempty"`
	TagSource      string         `json:"tag_source,omitempty" jsonschema:"tool (given when placed), label (journal label), parent (inherited from the algo order that created it) or okx (compact OKX tag only)"`
	Strategy       string         `json:"strategy"`
	OKXTag         string         `json:"okx_tag,omitempty"`
	Tool           string         `json:"tool,omitempty" jsonschema:"the order tool that placed it, or okx when it was only seen on OKX"`
	Side           string         `json:"side,omitempty"`
	PositionSide   string         `json:"position_side,omitempty"`
	Type           string         `json:"type,omitempty"`
	Size           string         `json:"size,omitempty"`
	SizeUnit       string         `json:"size_unit,omitempty"`
	Price          string         `json:"price,omitempty"`
	TriggerPrice   string         `json:"trigger_price,omitempty" jsonschema:"the price that triggers an algo order; a TP/SL or OCO repeats its stop-loss trigger here, see take_profit_trigger and stop_loss_trigger"`
	TakeProfit     string         `json:"take_profit_trigger,omitempty" jsonschema:"take-profit trigger of a TP/SL or OCO algo order, or of the TP/SL attached to a regular order"`
	TakeProfitPx   string         `json:"take_profit_order_price,omitempty" jsonschema:"-1 means a market order"`
	StopLoss       string         `json:"stop_loss_trigger,omitempty" jsonschema:"stop-loss trigger of a TP/SL or OCO algo order, or of the TP/SL attached to a regular order"`
	StopLossPx     string         `json:"stop_loss_order_price,omitempty" jsonschema:"-1 means a market order"`
	ReduceOnly     bool           `json:"reduce_only,omitempty"`
	Closes         string         `json:"closes,omitempty" jsonschema:"OKX order ID of the sale this buy closes"`
	ParentAlgoID   string         `json:"parent_algo_id,omitempty" jsonschema:"the algo order that created this order when it triggered"`
	Reason         string         `json:"reason,omitempty"`
	Plan           map[string]any `json:"plan,omitempty" jsonschema:"the approved entry plan given with the order"`
	State          string         `json:"state" jsonschema:"pending (written before sending), live, partially_filled, filled, canceled, rejected, not_placed, unknown; algo orders: live, triggered or ended"`
	Filled         string         `json:"filled,omitempty"`
	AveragePrice   string         `json:"average_price,omitempty"`
	Fee            string         `json:"fee,omitempty"`
	FeeCcy         string         `json:"fee_currency,omitempty"`
	Created        string         `json:"created"`
	Updated        string         `json:"updated"`
	Events         []EventView    `json:"events,omitempty"`
	Fills          []FillView     `json:"fills,omitempty"`
}

func at(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func (f Filter) match(e Entry) bool {
	if f.Tag != "" {
		if prefix, ok := strings.CutSuffix(f.Tag, "*"); ok {
			if !strings.HasPrefix(e.EffectiveTag, prefix) {
				return false
			}
		} else if e.EffectiveTag != f.Tag {
			return false
		}
	}
	if f.Strategy != "" && !strings.EqualFold(e.Strategy, f.Strategy) {
		return false
	}
	if f.Instrument != "" && e.Instrument != f.Instrument {
		return false
	}
	switch f.State {
	case "", "any":
	case "open":
		if !IsOpen(e.State) {
			return false
		}
	case "closed":
		if IsOpen(e.State) {
			return false
		}
	default:
		if e.State != f.State {
			return false
		}
	}
	return e.CreatedMS >= f.From && (f.To == 0 || e.CreatedMS < f.To)
}

// Select returns the orders matching the filter, newest first, and how many
// matched before the limit. With detail, each order carries its events and
// fills.
func Select(ctx context.Context, st *datastore.Store, account string, f Filter, detail bool) ([]OrderView, int, error) {
	orders, err := st.JournalOrders(ctx, account, 0, 0)
	if err != nil {
		return nil, 0, err
	}
	labels, err := st.Labels(ctx, account)
	if err != nil {
		return nil, 0, err
	}
	var fills map[string][]datastore.JournalFill
	if detail {
		all, err := st.JournalFills(ctx, account, 0, 0)
		if err != nil {
			return nil, 0, err
		}
		fills = map[string][]datastore.JournalFill{}
		for _, x := range all {
			fills[x.OrderID] = append(fills[x.OrderID], x)
		}
	}
	var out []OrderView
	total := 0
	for _, e := range Resolve(orders, labels) {
		if !f.match(e) {
			continue
		}
		total++
		if f.Limit > 0 && len(out) >= f.Limit {
			continue
		}
		v := OrderView{Kind: e.Kind, OrderID: e.OrderID, ClientOrderID: e.ClientID, Instrument: e.Instrument, InstrumentType: e.InstType,
			Tag: e.EffectiveTag, TagSource: e.TagSource, Strategy: e.Strategy, OKXTag: e.OKXTag, Tool: e.Tool, Side: e.Side,
			PositionSide: e.PosSide, Type: e.OrdType, Size: e.Size, SizeUnit: e.SizeUnit, Price: positive(e.Price),
			TriggerPrice: e.TriggerPrice, TakeProfit: e.TPTrigger, TakeProfitPx: e.TPPrice, StopLoss: e.SLTrigger, StopLossPx: e.SLPrice,
			ReduceOnly: e.ReduceOnly, Closes: e.ClosesSale, ParentAlgoID: e.ParentAlgoID,
			Reason: e.Reason, State: e.State, Filled: e.Filled, AveragePrice: positive(e.AvgPrice), Fee: e.Fee, FeeCcy: e.FeeCcy,
			Created: at(e.CreatedMS), Updated: at(e.UpdatedMS)}
		if e.Plan != "" {
			var plan map[string]any
			if json.Unmarshal([]byte(e.Plan), &plan) == nil {
				v.Plan = plan
			}
		}
		if detail {
			events, err := st.JournalEvents(ctx, e.ID)
			if err != nil {
				return nil, 0, err
			}
			for _, ev := range events {
				v.Events = append(v.Events, EventView{At: at(ev.AtMS), Event: ev.Event, Detail: ev.Detail})
			}
			if e.Kind == "order" && e.OrderID != "" {
				for _, x := range fills[e.OrderID] {
					v.Fills = append(v.Fills, FillView{At: at(x.TsMS), Price: x.Price, Size: x.Size, Fee: x.Fee, FeeCcy: x.FeeCcy,
						PnL: nonZero(x.PnL), ExecType: x.ExecType})
				}
			}
		}
		out = append(out, v)
	}
	return out, total, nil
}

// Results loads the journal and computes the results by strategy.
func Results(ctx context.Context, st *datastore.Store, account string, o PnLOptions) ([]StrategyResult, error) {
	orders, err := st.JournalOrders(ctx, account, 0, 0)
	if err != nil {
		return nil, err
	}
	labels, err := st.Labels(ctx, account)
	if err != nil {
		return nil, err
	}
	fills, err := st.JournalFills(ctx, account, 0, 0)
	if err != nil {
		return nil, err
	}
	return StrategyPnL(Resolve(orders, labels), fills, labels, o), nil
}

func positive(s string) string {
	if s == "" || s == "-1" || strings.Trim(s, "0.") == "" {
		return ""
	}
	return s
}

func nonZero(s string) string {
	if strings.Trim(s, "0.-") == "" {
		return ""
	}
	return s
}
