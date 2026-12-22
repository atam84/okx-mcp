package mcpserver

import (
	"context"
	"fmt"
	"math/big"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/okx"
)

type trailingInput struct {
	Instrument   string `json:"instrument"`
	Size         string `json:"size" jsonschema:"base units to sell on cash Spot or contracts to close on an existing swap position"`
	PositionSide string `json:"position_side,omitempty"`
	MarginMode   string `json:"margin_mode,omitempty"`
	Ratio        string `json:"callback_ratio,omitempty" jsonschema:"positive fraction below 1, e.g. 0.02 for 2 percent, exclusive with callback_spread"`
	Spread       string `json:"callback_spread,omitempty" jsonschema:"positive price distance in quote currency, exclusive with callback_ratio"`
	Activation   string `json:"activation_price,omitempty" jsonschema:"price from which to track, omit for immediate tracking"`
	Tag          string `json:"tag,omitempty" jsonschema:"optional strategy tag kept in the local order journal, such as T-ARB-4: letters, digits, - _ or ., up to 48. OKX receives its letters and digits, cut to 16"`
}

func (s *service) placeTrailingStop(ctx context.Context, _ *mcp.CallToolRequest, in trailingInput) (*mcp.CallToolResult, OrderResult, error) {
	var zero OrderResult
	id, err := parseInstrument(in.Instrument)
	if err != nil {
		return nil, zero, err
	}
	size, sz, err := positiveDecimal("size", in.Size)
	if err != nil {
		return nil, zero, err
	}
	ratio, ratioText, err := optionalDecimal("callback_ratio", in.Ratio)
	if err != nil || ratio != nil && ratio.Cmp(big.NewRat(1, 1)) >= 0 {
		return nil, zero, fmt.Errorf("callback_ratio must be a positive fraction below one")
	}
	spread, spreadText, err := optionalDecimal("callback_spread", in.Spread)
	if err != nil {
		return nil, zero, err
	}
	if (ratio == nil) == (spread == nil) {
		return nil, zero, fmt.Errorf("specify exactly one of callback_ratio and callback_spread")
	}
	activation, activeText, err := optionalDecimal("activation_price", in.Activation)
	if err != nil {
		return nil, zero, err
	}
	side, mode, err := parsePositionFilters(in.PositionSide, in.MarginMode)
	if err != nil {
		return nil, zero, err
	}
	tag, okxTag, err := journal.ParseTag(in.Tag)
	if err != nil {
		return nil, zero, err
	}
	cfg, err := s.requireTradeKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	inst, err := s.tradableInstrument(ctx, id)
	if err != nil {
		return nil, zero, err
	}
	if inst.State != "live" {
		return nil, zero, fmt.Errorf("trailing stops require a live instrument")
	}
	if err := checkSize(inst, size, "size"); err != nil {
		return nil, zero, err
	}
	if spread != nil {
		if err := checkTick(inst, spread, "callback_spread"); err != nil {
			return nil, zero, err
		}
	}
	if activation != nil {
		if err := checkTick(inst, activation, "activation_price"); err != nil {
			return nil, zero, err
		}
	}
	req := okx.AlgoOrderRequest{InstID: id, OrdType: "move_order_stop", AlgoClOrdID: newClientOrderID(), Side: "sell", Sz: sz, ActivePx: activeText, CallbackSpread: spreadText, CallbackRatio: ratioText, Tag: okxTag}
	reducing := false
	switch inst.InstType {
	case okx.InstSpot:
		if mode != "" || side != "" || spotTradeMode(cfg) != "cash" {
			return nil, zero, fmt.Errorf("Spot trailing stops require cash mode without position or margin options")
		}
		req.TdMode = "cash"
	case okx.InstSwap:
		if cfg.AcctLv == okx.AcctSpot {
			return nil, zero, fmt.Errorf("cannot protect a swap in Spot account mode")
		}
		p, err := s.findPosition(ctx, id, side, mode)
		if err != nil {
			return nil, zero, err
		}
		if p.InstType != okx.InstSwap || p.MgnMode != "cross" && p.MgnMode != "isolated" || size.Cmp(new(big.Rat).Abs(decimal(p.Pos))) > 0 {
			return nil, zero, fmt.Errorf("invalid swap position or size exceeds holding")
		}
		req.TdMode = p.MgnMode
		if !positionIsLong(p) {
			req.Side = "buy"
		}
		if longShort(cfg) && (p.PosSide == "long" || p.PosSide == "short") {
			req.PosSide = p.PosSide
		} else if cfg.PosMode == "net_mode" && p.PosSide == "net" {
			req.ReduceOnly = true
		} else {
			return nil, zero, fmt.Errorf("position and account modes disagree")
		}
		reducing = true
	default:
		return nil, zero, fmt.Errorf("unsupported trailing stop instrument")
	}
	last, err := s.lastPrice(ctx, id)
	if err != nil {
		return nil, zero, err
	}
	ref := last
	if activation != nil {
		if req.Side == "sell" && activation.Cmp(last) <= 0 || req.Side == "buy" && activation.Cmp(last) >= 0 {
			return nil, zero, fmt.Errorf("activation must be above the last price for a sell or below it for a buy, omit for immediate tracking")
		}
		ref = activation
	}
	if req.Side == "sell" && spread != nil && spread.Cmp(ref) >= 0 {
		return nil, zero, fmt.Errorf("callback_spread must be smaller than the starting price for a sell")
	}
	return s.submitStandalone(ctx, nil, cfg, inst, req, size, ref, sizeUnit(inst.InstType, req.TgtCcy), reducing, nil,
		algoRow("place_trailing_stop", tag, inst, req, "", s.opts.Now().UnixMilli()))
}

// before, when set, runs after every check and just before the request.
func (s *service) submitStandalone(ctx context.Context, sent *bool, cfg okx.AccountConfig, inst okx.Instrument, req okx.AlgoOrderRequest, size, ref *big.Rat, unit string, reducing bool, before func(*OrderResult) error, row datastore.JournalOrder) (*mcp.CallToolResult, OrderResult, error) {
	var zero OrderResult
	m, err := s.market(ctx)
	if err != nil {
		return nil, zero, err
	}
	result := s.newResult("placed", inst.InstID)

	if err := s.checkLimit(&result, notionalUSDT(m.graph, inst, size, ref, unit), reducing); err != nil {
		return nil, zero, err
	}
	increasing := !reducing && !cashExit(cfg, req.TdMode, req.Side)
	if err := s.checkDrawdown(ctx, cfg.UID, increasing); err != nil {
		return nil, zero, err
	}
	if before != nil {
		if err := before(&result); err != nil {
			return nil, zero, err
		}
	}
	jt, err := s.journalIntent(ctx, row.Tool, cfg.UID, increasing, row)
	if err != nil {
		return nil, zero, err
	}
	if sent != nil {
		*sent = true
	}
	ack, err := s.ex.PlaceAlgoOrder(ctx, req)
	if err != nil {
		jt.failed(ctx, 0, err)
		return nil, zero, orderFailure("place "+req.OrdType+" "+req.AlgoClOrdID, inst.InstID, "", err)
	}
	if ack.AlgoID == "" || ack.AlgoClOrdID != "" && ack.AlgoClOrdID != req.AlgoClOrdID {
		jt.update(ctx, 0, datastore.OrderChange{State: "unknown"}, "unknown", "unverified acknowledgement")
		return nil, zero, fmt.Errorf("unverified acknowledgement for %s, check get_open_orders before any retry", req.AlgoClOrdID)
	}
	jt.accepted(ctx, 0, ack.AlgoID, "live")
	jt.annotate(&result)
	result.Tag = row.Tag
	result.AlgoID, result.ClientOrderID = ack.AlgoID, req.AlgoClOrdID
	result.Order = &OrderView{Kind: "algo", State: "accepted", Instrument: req.InstID, InstrumentType: inst.InstType, OrderID: ack.AlgoID, ClientOrderID: req.AlgoClOrdID, Type: req.OrdType, Side: req.Side, PositionSide: req.PosSide, TradeMode: req.TdMode, Size: req.Sz, SizeUnit: unit, ReduceOnly: req.ReduceOnly, TriggerPrice: req.TriggerPx, TriggerPriceType: req.TriggerPxType, Price: orderPrice(okx.Text(req.OrderPx)), ActivePrice: req.ActivePx, CallbackRatio: req.CallbackRatio, CallbackSpread: req.CallbackSpread}
	result.Notes = append(result.Notes, "Accepted by OKX. The estimate is not a guaranteed fill price. Check get_open_orders for current status.")
	s.tradingNotes(&result, cfg, inst.InstType == okx.InstSpot)
	return nil, result, nil
}
