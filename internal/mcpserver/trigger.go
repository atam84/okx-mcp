package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

type triggerInput struct {
	Plan         *entryPlan `json:"plan,omitempty" jsonschema:"required for new or increased exposure. Must reflect the user-approved risk plan"`
	Closes       string     `json:"closes,omitempty" jsonschema:"Spot buys only, instead of plan: the OKX order ID of an executed Spot sell of the same pair within 90 days that this stop-buy closes. Its full value stays reserved against the sale"`
	Instrument   string     `json:"instrument"`
	Side         string     `json:"side" jsonschema:"buy or sell"`
	Size         string     `json:"size" jsonschema:"base quantity for Spot except quote amount for Spot market buys, contracts for swaps"`
	SizeUnit     string     `json:"size_unit,omitempty" jsonschema:"quote is required for a Spot market buy, otherwise omit or use base"`
	Trigger      string     `json:"trigger_price"`
	Source       string     `json:"trigger_price_type,omitempty" jsonschema:"last (default), mark or index. Spot only supports last"`
	Execution    string     `json:"order_price" jsonschema:"explicit market or positive limit price"`
	PositionSide string     `json:"position_side,omitempty"`
	MarginMode   string     `json:"margin_mode,omitempty"`
	ReduceOnly   bool       `json:"reduce_only,omitempty"`
	Tag          string     `json:"tag,omitempty" jsonschema:"optional strategy tag kept in the local order journal, such as T-ARB-4: letters, digits, - _ or ., up to 48. OKX receives its letters and digits, cut to 16"`
}

func (s *service) placeTriggerOrder(ctx context.Context, _ *mcp.CallToolRequest, in triggerInput) (_ *mcp.CallToolResult, _ OrderResult, failure error) {
	sent := false
	defer s.auditRefusal("place_trigger_order", &sent, &failure)
	var zero OrderResult
	id, err := parseInstrument(in.Instrument)
	if err != nil {
		return nil, zero, err
	}
	trigger, text, err := positiveDecimal("trigger_price", in.Trigger)
	if err != nil {
		return nil, zero, err
	}
	source, err := triggerPriceType(in.Source)
	if err != nil {
		return nil, zero, err
	}
	if source == "" {
		source = "last"
	}
	if instTypeOf(id) == okx.InstSpot && source != "last" {
		return nil, zero, fmt.Errorf("Spot requires last as trigger_price_type")
	}
	size, _, err := positiveDecimal("size", in.Size)
	if err != nil {
		return nil, zero, err
	}
	base := placeOrderInput{Instrument: id, Side: strings.ToLower(strings.TrimSpace(in.Side)), Size: in.Size, SizeUnit: strings.ToLower(strings.TrimSpace(in.SizeUnit)), MarginMode: in.MarginMode, PositionSide: in.PositionSide, ReduceOnly: in.ReduceOnly, Tag: in.Tag}
	ref := trigger
	priceText := "-1"
	if strings.EqualFold(strings.TrimSpace(in.Execution), "market") {
		base.OrderType = "market"
		quoteBuy := instTypeOf(id) == okx.InstSpot && base.Side == "buy"
		if quoteBuy != (base.SizeUnit == unitQuote) {
			return nil, zero, fmt.Errorf("size_unit quote is required exclusively for a Spot market buy")
		}
	} else {
		price, px, err := positiveDecimal("order_price", in.Execution)
		if err != nil {
			return nil, zero, err
		}
		base.OrderType, base.Price, priceText = "limit", px, px
		if price.Cmp(ref) > 0 {
			ref = price
		}
	}
	prepared, err := s.prepareOrder(ctx, base, nil)
	if err != nil {
		return nil, zero, err
	}
	if err := checkTick(prepared.inst, trigger, "trigger_price"); err != nil {
		return nil, zero, err
	}
	r := prepared.request
	req := okx.AlgoOrderRequest{InstID: id, OrdType: "trigger", AlgoClOrdID: r.ClOrdID, Side: r.Side, TdMode: r.TdMode, PosSide: r.PosSide, Sz: r.Sz, ReduceOnly: r.ReduceOnly, TriggerPx: text, TriggerPxType: source, OrderPx: priceText, Tag: r.Tag}
	var ticket *closeTicket
	if prepared.increasesRisk() {
		if priceText == "-1" {
			prepared.ref = trigger
			m, err := s.market(ctx)
			if err != nil {
				return nil, zero, err
			}
			prepared.value = notionalUSDT(m.graph, prepared.inst, size, trigger, sizeUnit(prepared.inst.InstType, r.TgtCcy))
		}
		if strings.TrimSpace(in.Closes) != "" {
			if ticket, err = s.checkClose(ctx, prepared, in.Closes, "trigger", req.AlgoClOrdID, in.Plan); err != nil {
				return nil, zero, err
			}
			defer ticket.release()
		} else if _, err = s.orderRisk(prepared, in.Plan); err != nil {
			return nil, zero, err
		}
		if prepared.spotBuy() {
			release, err := s.checkBudgets(ctx, prepared.cfg.UID, []budgetBuy{{tag: prepared.tag, closes: ticket != nil, value: prepared.value}})
			if err != nil {
				return nil, zero, err
			}
			defer release()
		}
	} else if strings.TrimSpace(in.Closes) != "" {
		return nil, zero, fmt.Errorf("closes applies only to Spot buys")
	}
	var before func(*OrderResult) error
	if ticket != nil {
		before = func(r *OrderResult) error {
			r.Closes = ticket.rec.Sale
			return ticket.record()
		}
	}
	row := algoRow("place_trigger_order", prepared.tag, prepared.inst, req, in.Closes, s.opts.Now().UnixMilli())
	if in.Plan != nil {
		row.Reason = in.Plan.Reason
		if b, err := json.Marshal(in.Plan); err == nil {
			row.Plan = string(b)
		}
	}
	return s.submitStandalone(ctx, &sent, prepared.cfg, prepared.inst, req, size, ref, sizeUnit(prepared.inst.InstType, r.TgtCcy), !prepared.result.LimitApplies, before, row)
}
