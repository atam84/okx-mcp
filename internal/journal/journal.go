// Package journal keeps the account's order journal (PL-08): tags given to
// orders, their changes and executions as read from OKX, and the results by
// strategy. It only reads the account; labels change the journal alone.
package journal

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/riskstate"
)

// Untagged groups the orders that carry no tag.
const Untagged = "untagged"

var (
	tagPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,47}$`)
	notAlnum   = regexp.MustCompile(`[^A-Za-z0-9]`)
	orderID    = regexp.MustCompile(`^[0-9]{1,32}$`)
)

// MaxOKXTag is the length of OKX's own order tag.
const MaxOKXTag = 16

// ParseTag checks a local tag such as T-ARB-4 and returns it with the
// compact form sent to OKX: its letters and digits, cut to 16.
func ParseTag(s string) (tag, compact string, err error) {
	tag = strings.TrimSpace(s)
	if tag == "" {
		return "", "", nil
	}
	if !tagPattern.MatchString(tag) {
		return "", "", fmt.Errorf("tag must be 1 to 48 letters, digits, '-', '_' or '.', starting with a letter or digit, such as T-ARB-4")
	}
	compact = notAlnum.ReplaceAllString(tag, "")
	if len(compact) > MaxOKXTag {
		compact = compact[:MaxOKXTag]
	}
	return tag, compact, nil
}

// Strategy is the part of a tag before its first '-', or Untagged.
func Strategy(tag string) string {
	if tag == "" {
		return Untagged
	}
	prefix, _, _ := strings.Cut(tag, "-")
	return prefix
}

// Account is the account fingerprint the journal rows are filed under.
func Account(demo bool, uid string) string { return riskstate.Account(demo, uid) }

// ClosesLedger is the S02 ledger of closing buys of an account.
func ClosesLedger(riskRoot string, demo bool, uid string) string {
	return riskstate.Dir(filepath.Join(riskRoot, "closes"), demo, uid) + ".jsonl"
}

// ReadClosesLedger maps the client order IDs of closing buys to the OKX
// order IDs of the sales they close. A missing ledger is empty.
func ReadClosesLedger(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		var r struct {
			Sale     string `json:"sale_order_id"`
			ClientID string `json:"client_order_id"`
		}
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil || r.ClientID == "" || !orderID.MatchString(r.Sale) {
			return nil, errors.New("closes ledger unreadable")
		}
		out[r.ClientID] = r.Sale
	}
	return out, lines.Err()
}

// ValidOrderID reports whether s looks like an OKX order or algo ID.
func ValidOrderID(s string) bool { return orderID.MatchString(s) }

// Open states: the order can still change.
var openStates = map[string]bool{"pending": true, "live": true, "partially_filled": true, "pause": true, "partially_effective": true}

// IsOpen reports whether a journal state can still change.
func IsOpen(state string) bool { return openStates[state] }

// Entry is a journal order with its effective tag and closing link: a
// label overrides the tag given when the order was placed; an order created
// by an algo order inherits the algo order's tag and link; an order known
// only from OKX falls back to its compact OKX tag.
type Entry struct {
	datastore.JournalOrder
	EffectiveTag string
	TagSource    string // tool, label, parent, okx or empty
	ClosesSale   string
	Strategy     string
}

// Resolve gives every order its effective tag and closing link.
func Resolve(orders []datastore.JournalOrder, labels map[string]datastore.Label) []Entry {
	algoByID, algoByClient, attached := map[string]int{}, map[string]int{}, map[string]int{}
	for i, o := range orders {
		switch {
		case o.Kind == "algo":
			if o.OrderID != "" {
				algoByID[o.OrderID] = i
			}
			if o.ClientID != "" {
				algoByClient[o.ClientID] = i
			}
		case o.AttachClientID != "":
			attached[o.AttachClientID] = i
		}
	}
	own := func(o datastore.JournalOrder) (string, string, string) {
		tag, source, closes := o.Tag, "", o.Closes
		if tag != "" {
			source = "tool"
		}
		if l, ok := labels[o.OrderID]; ok && o.OrderID != "" {
			if l.Tag != "" {
				tag, source = l.Tag, "label"
			}
			if l.Closes != "" {
				closes = l.Closes
			}
		}
		return tag, source, closes
	}
	out := make([]Entry, len(orders))
	for i, o := range orders {
		tag, source, closes := own(o)
		if tag == "" || closes == "" {
			parent := -1
			if j, ok := algoByID[o.ParentAlgoID]; ok && o.ParentAlgoID != "" {
				parent = j
			} else if j, ok := algoByClient[o.ParentAlgoClientID]; ok && o.ParentAlgoClientID != "" {
				parent = j
			} else if j, ok := attached[o.ParentAlgoClientID]; ok && o.ParentAlgoClientID != "" {
				parent = j
			}
			if parent >= 0 && parent != i {
				ptag, _, pcloses := own(orders[parent])
				if tag == "" && ptag != "" {
					tag, source = ptag, "parent"
				}
				if closes == "" {
					closes = pcloses
				}
			}
		}
		if tag == "" && o.OKXTag != "" {
			tag, source = o.OKXTag, "okx"
		}
		out[i] = Entry{JournalOrder: o, EffectiveTag: tag, TagSource: source, ClosesSale: closes, Strategy: Strategy(tag)}
	}
	return out
}

// sizeUnit names the unit of an order's size.
func sizeUnit(instType, tgtCcy string) string {
	switch instType {
	case okx.InstSpot, okx.InstMargin:
		if tgtCcy == "quote_ccy" {
			return "quote"
		}
		return "base"
	}
	return "contracts"
}

func ms(t okx.Text) int64 {
	var n int64
	_, _ = fmt.Sscan(string(t), &n)
	return n
}

// Legs reads the take-profit and stop-loss of an order: a leg without a
// positive trigger is absent, and an order price of -1 is a market order.
func Legs(tpTrigger, tpPrice, slTrigger, slPrice string) (string, string, string, string) {
	leg := func(trigger, price string) (string, string) {
		trigger = strings.TrimSpace(trigger)
		if trigger == "" || trigger == "-1" || strings.Trim(trigger, "0.") == "" {
			return "", ""
		}
		return trigger, strings.TrimSpace(price)
	}
	a, b := leg(tpTrigger, tpPrice)
	c, d := leg(slTrigger, slPrice)
	return a, b, c, d
}

// FromOrder records a regular order as read from OKX, with its attached
// TP/SL.
func FromOrder(o okx.Order) datastore.JournalOrder {
	row := fromOrder(o)
	tp, tpPx, sl, slPx := o.TpTriggerPx, o.TpOrdPx, o.SlTriggerPx, o.SlOrdPx
	if len(o.AttachAlgoOrds) > 0 {
		a := o.AttachAlgoOrds[0]
		tp, tpPx, sl, slPx = a.TpTriggerPx, a.TpOrdPx, a.SlTriggerPx, a.SlOrdPx
	}
	row.TPTrigger, row.TPPrice, row.SLTrigger, row.SLPrice = Legs(string(tp), string(tpPx), string(sl), string(slPx))
	return row
}

func fromOrder(o okx.Order) datastore.JournalOrder {
	return datastore.JournalOrder{Kind: "order", OrderID: o.OrdID, ClientID: o.ClOrdID, Instrument: o.InstID, InstType: o.InstType,
		Tool: "okx", OKXTag: o.Tag, Side: o.Side, PosSide: o.PosSide, OrdType: o.OrdType, Size: string(o.Sz),
		SizeUnit: sizeUnit(o.InstType, o.TgtCcy), Price: string(o.Px), ReduceOnly: strings.EqualFold(string(o.ReduceOnly), "true"),
		ParentAlgoID: o.AlgoID, ParentAlgoClientID: o.AlgoClOrdID, State: o.State, Filled: string(o.AccFillSz),
		AvgPrice: string(o.AvgPx), Fee: string(o.Fee), FeeCcy: o.FeeCcy, CreatedMS: ms(o.CTime)}
}

// FromAlgo records an open algo order as read from OKX. TriggerPrice keeps
// one trigger, the stop-loss's for a TP/SL or OCO; both legs are kept apart.
func FromAlgo(a okx.AlgoOrder) datastore.JournalOrder {
	trigger := firstText(a.TriggerPx, a.SlTriggerPx, a.TpTriggerPx, a.MoveTriggerPx, a.ActivePx)
	row := datastore.JournalOrder{Kind: "algo", OrderID: a.AlgoID, ClientID: a.AlgoClOrdID, Instrument: a.InstID, InstType: a.InstType,
		Tool: "okx", OKXTag: a.Tag, Side: a.Side, PosSide: a.PosSide, OrdType: a.OrdType, Size: string(a.Sz),
		SizeUnit: sizeUnit(a.InstType, a.TgtCcy), Price: string(a.OrdPx), TriggerPrice: trigger,
		ReduceOnly: strings.EqualFold(string(a.ReduceOnly), "true"), State: a.State, CreatedMS: ms(a.CTime)}
	row.TPTrigger, row.TPPrice, row.SLTrigger, row.SLPrice = Legs(string(a.TpTriggerPx), string(a.TpOrdPx), string(a.SlTriggerPx), string(a.SlOrdPx))
	return row
}

// FromFill records an execution as read from OKX.
func FromFill(f okx.Fill) datastore.JournalFill {
	ts := ms(f.FillTime)
	if ts == 0 {
		ts = ms(f.Ts)
	}
	return datastore.JournalFill{BillID: f.BillID, InstType: f.InstType, Instrument: f.InstID, TradeID: f.TradeID, OrderID: f.OrdID,
		ClientID: f.ClOrdID, Side: f.Side, PosSide: f.PosSide, ExecType: f.ExecType, Price: string(f.FillPx), Size: string(f.FillSz),
		Fee: string(f.Fee), FeeCcy: f.FeeCcy, PnL: string(f.FillPnl), OKXTag: f.Tag, TsMS: ts}
}

func firstText(values ...okx.Text) string {
	for _, v := range values {
		if s := strings.TrimSpace(string(v)); s != "" && s != "-1" {
			return s
		}
	}
	return ""
}
