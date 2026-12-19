package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

type triggerInput struct {
	Instrument   string `json:"instrument"`
	Side         string `json:"side" jsonschema:"buy or sell"`
	Size         string `json:"size" jsonschema:"base quantity for Spot except quote amount for Spot market buys, contracts for swaps"`
	SizeUnit     string `json:"size_unit,omitempty" jsonschema:"quote is required for a Spot market buy, otherwise omit or use base"`
	Trigger      string `json:"trigger_price"`
	Source       string `json:"trigger_price_type,omitempty" jsonschema:"last (default), mark or index. Spot only supports last"`
	Execution    string `json:"order_price" jsonschema:"explicit market or positive limit price"`
	PositionSide string `json:"position_side,omitempty"`
	MarginMode   string `json:"margin_mode,omitempty"`
	ReduceOnly   bool   `json:"reduce_only,omitempty"`
}

func (s *service) placeTriggerOrder(ctx context.Context, _ *mcp.CallToolRequest, in triggerInput) (*mcp.CallToolResult, OrderResult, error) {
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
	base := placeOrderInput{Instrument: id, Side: strings.ToLower(strings.TrimSpace(in.Side)), Size: in.Size, SizeUnit: strings.ToLower(strings.TrimSpace(in.SizeUnit)), MarginMode: in.MarginMode, PositionSide: in.PositionSide, ReduceOnly: in.ReduceOnly}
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
	req := okx.AlgoOrderRequest{InstID: id, OrdType: "trigger", AlgoClOrdID: r.ClOrdID, Side: r.Side, TdMode: r.TdMode, PosSide: r.PosSide, Sz: r.Sz, ReduceOnly: r.ReduceOnly, TriggerPx: text, TriggerPxType: source, OrderPx: priceText}
	return s.submitStandalone(ctx, prepared.cfg, prepared.inst, req, size, ref, sizeUnit(prepared.inst.InstType, r.TgtCcy), !prepared.result.LimitApplies)
}
