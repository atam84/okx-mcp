package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

// The trading tools. Each one re-reads the key's permissions and the account
// modes first, validates the request against the instrument's rules and the
// per-order value limit, and sends exactly one request to OKX: a failed or
// uncertain request is never retried.

var decimalPattern = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)

// positiveDecimal parses a plain decimal such as "0.015"; exponents and
// fractions are refused so the text sent to OKX is exactly what was checked.
func positiveDecimal(name, text string) (*big.Rat, string, error) {
	t := strings.TrimSpace(text)
	n, ok := new(big.Rat).SetString(t)
	if !decimalPattern.MatchString(t) || !ok || n.Sign() <= 0 {
		return nil, "", fmt.Errorf("%s must be a positive decimal number such as 0.01", name)
	}
	return n, t, nil
}

func optionalDecimal(name, text string) (*big.Rat, string, error) {
	if strings.TrimSpace(text) == "" {
		return nil, "", nil
	}
	return positiveDecimal(name, text)
}

// tpslOrderPrice is a TP/SL order price: empty or "market" means a market
// order, which OKX writes as -1.
func tpslOrderPrice(name, text string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(text))
	if t == "" || t == "market" || t == "-1" {
		return "-1", nil
	}
	_, s, err := positiveDecimal(name, t)
	return s, err
}

func triggerPriceType(text string) (string, error) {
	switch t := strings.ToLower(strings.TrimSpace(text)); t {
	case "", "last", "mark", "index":
		return t, nil
	}
	return "", fmt.Errorf("trigger_price_type must be last, mark or index")
}

func newClientOrderID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return "mcp" + hex.EncodeToString(b[:])
}

// OrderResult reports one trading request.
type OrderResult struct {
	Action             string     `json:"action" jsonschema:"placed, amended, canceled or closing"`
	DemoTrading        bool       `json:"demo_trading,omitempty" jsonschema:"true when this used OKX demo trading (simulated funds)"`
	Instrument         string     `json:"instrument"`
	OrderID            string     `json:"order_id,omitempty"`
	ClientOrderID      string     `json:"client_order_id,omitempty" jsonschema:"set by this server; get_order accepts it"`
	AlgoID             string     `json:"algo_id,omitempty" jsonschema:"for algorithmic orders; cancel_algo_order takes it"`
	Closes             string     `json:"closes_order_id,omitempty" jsonschema:"the sale this buy closes, recorded in the local closing ledger"`
	Tag                string     `json:"tag,omitempty" jsonschema:"the strategy tag recorded in the order journal"`
	EstimatedValueUSDT *string    `json:"estimated_value_usdt" jsonschema:"size at the limit or trigger price, or the last price for market orders, in USDT"`
	OrderLimitUSDT     string     `json:"order_limit_usdt" jsonschema:"the server's per-order value limit"`
	LimitApplies       bool       `json:"limit_applies" jsonschema:"false for orders that can only reduce or close a position"`
	Order              *OrderView `json:"order,omitempty" jsonschema:"the order as OKX reported it right after the request"`
	Notes              []string   `json:"notes"`
}

func (s *service) newResult(action, instID string) OrderResult {
	return OrderResult{Action: action, DemoTrading: s.opts.Demo, Instrument: instID,
		OrderLimitUSDT: portfolio.FormatDecimal(s.maxOrder(), 2), Notes: []string{}}
}

// orderFailure explains a failed request. When OKX may still have executed
// it, the model is told to check before anything is sent again.
func orderFailure(action, instID, clOrdID string, err error) error {
	if okx.OutcomeUnknown(err) {
		check := "get_open_orders"
		if clOrdID != "" {
			check = fmt.Sprintf("get_order with instrument %s and client_order_id %s", instID, clOrdID)
		}
		return fmt.Errorf("could not confirm whether OKX executed the request to %s (%v); do not send it again before checking %s", action, err, check)
	}
	return fmt.Errorf("OKX did not %s: %w", action, err)
}

// checkLimit refuses an order above the per-order limit, or one whose value
// cannot be estimated, unless it can only reduce a position.
func (s *service) checkLimit(r *OrderResult, value *big.Rat, reducing bool) error {
	r.LimitApplies = !reducing
	if value != nil {
		r.EstimatedValueUSDT = fixed(value, 2)
	}
	if reducing {
		return nil
	}
	if value == nil {
		return fmt.Errorf("could not estimate this order's value in USDT, so the per-order limit cannot be checked; nothing was sent")
	}
	if limit := s.maxOrder(); value.Cmp(limit) > 0 {
		return fmt.Errorf("this order is worth about %s USDT, above the per-order limit of %s USDT; nothing was sent. "+
			"The limit is set when the server starts (-max-order-usdt or OKX_MAX_ORDER_USDT); do not split the order to get around it",
			portfolio.FormatDecimal(value, 2), portfolio.FormatDecimal(limit, 2))
	}
	return nil
}

// tradableInstrument allows Spot pairs and linear perpetual swaps that trade now.
func (s *service) tradableInstrument(ctx context.Context, instID string) (okx.Instrument, error) {
	switch instTypeOf(instID) {
	case okx.InstSpot, okx.InstSwap:
	default:
		return okx.Instrument{}, fmt.Errorf("only Spot pairs (BTC-USDT) and perpetual swaps (BTC-USDT-SWAP) can be traded with this server")
	}
	inst, err := s.lookupInstrument(ctx, instID)
	if err != nil {
		return okx.Instrument{}, err
	}
	if inst.State != "live" && inst.State != "post_only" {
		return okx.Instrument{}, fmt.Errorf("%s is not trading now (state %q)", instID, inst.State)
	}
	if inst.InstType == okx.InstSwap && inst.CtType != "linear" {
		return okx.Instrument{}, fmt.Errorf("%s is an inverse (coin-margined) swap; only linear (USDT- or USDC-margined) perpetual swaps can be traded", instID)
	}
	return inst, nil
}

// checkSize enforces the instrument's lot and minimum size.
func checkSize(inst okx.Instrument, size *big.Rat, what string) error {
	if lot := decimal(inst.LotSz); lot != nil && !isMultiple(size, lot) {
		return fmt.Errorf("%s must be a multiple of the lot size %s (%s)", what, formatStep(inst.LotSz), sizeWords(inst))
	}
	if minimum := decimal(inst.MinSz); minimum != nil && size.Cmp(minimum) < 0 {
		return fmt.Errorf("%s is below the minimum of %s (%s)", what, formatStep(inst.MinSz), sizeWords(inst))
	}
	return nil
}

func checkTick(inst okx.Instrument, price *big.Rat, what string) error {
	if tick := decimal(inst.TickSz); tick != nil && !isMultiple(price, tick) {
		return fmt.Errorf("%s must be a multiple of the tick size %s", what, formatStep(inst.TickSz))
	}
	return nil
}

func sizeWords(inst okx.Instrument) string {
	if inst.InstType == okx.InstSpot {
		return "in " + inst.BaseCcy
	}
	return fmt.Sprintf("in contracts of %s %s", formatStep(inst.CtVal), inst.CtValCcy)
}

func spotTradeMode(cfg okx.AccountConfig) string {
	if cfg.AcctLv == okx.AcctMultiCurrency || cfg.AcctLv == okx.AcctPortfolio {
		return "cross"
	}
	return "cash"
}

func longShort(cfg okx.AccountConfig) bool { return cfg.PosMode == "long_short_mode" }

func (s *service) lastPrice(ctx context.Context, instID string) (*big.Rat, error) {
	t, err := s.ex.Ticker(ctx, instID)
	if err != nil {
		return nil, fmt.Errorf("market price: %w", err)
	}
	last := decimal(t.Last)
	if last == nil || last.Sign() <= 0 {
		return nil, fmt.Errorf("OKX reports no market price for %s", instID)
	}
	return last, nil
}

// attachOrderState adds the order's current state to a result, best effort.
func (s *service) attachOrderState(ctx context.Context, r *OrderResult, instID, ordID, clOrdID string) {
	o, err := s.ex.OrderDetails(ctx, instID, ordID, clOrdID)
	if err != nil {
		r.Notes = append(r.Notes, fmt.Sprintf("the request was accepted, but the order's state could not be read yet (%v); check get_order", err))
		return
	}
	view := regularOrderView(o)
	r.Order = &view
	if r.OrderID == "" {
		r.OrderID = o.OrdID
	}
}

func (s *service) tradingNotes(r *OrderResult, cfg okx.AccountConfig, spot bool) {
	if spot && spotTradeMode(cfg) == "cross" && isTrue(cfg.AutoLoan) {
		r.Notes = append(r.Notes, "this account borrows automatically: a Spot order larger than the balance borrows the difference")
	}
}

type tpslSpec struct {
	tp, sl                 *big.Rat
	tpText, slText         string
	tpOrdPrice, slOrdPrice string
	triggerType            string
}

func parseTPSL(tpTrigger, tpPrice, slTrigger, slPrice, trigType string) (tpslSpec, error) {
	var t tpslSpec
	var err error
	if t.tp, t.tpText, err = optionalDecimal("take_profit_trigger_price", tpTrigger); err != nil {
		return t, err
	}
	if t.sl, t.slText, err = optionalDecimal("stop_loss_trigger_price", slTrigger); err != nil {
		return t, err
	}
	if t.tp == nil && strings.TrimSpace(tpPrice) != "" || t.sl == nil && strings.TrimSpace(slPrice) != "" {
		return t, fmt.Errorf("an order price for a take-profit or stop-loss needs its trigger price")
	}
	if t.tp != nil {
		if t.tpOrdPrice, err = tpslOrderPrice("take_profit_order_price", tpPrice); err != nil {
			return t, err
		}
	}
	if t.sl != nil {
		if t.slOrdPrice, err = tpslOrderPrice("stop_loss_order_price", slPrice); err != nil {
			return t, err
		}
	}
	t.triggerType, err = triggerPriceType(trigType)
	return t, err
}

func (t tpslSpec) any() bool { return t.tp != nil || t.sl != nil }

// checkDirection requires a take-profit on the profitable side of ref and a
// stop-loss on the losing side, for a long (or a Spot holding) or a short.
func (t tpslSpec) checkDirection(long bool, ref *big.Rat, refName string) error {
	refText := portfolio.FormatRate(ref)
	if long {
		if t.tp != nil && t.tp.Cmp(ref) <= 0 {
			return fmt.Errorf("for a long position or a holding the take-profit trigger must be above the %s (%s)", refName, refText)
		}
		if t.sl != nil && t.sl.Cmp(ref) >= 0 {
			return fmt.Errorf("for a long position or a holding the stop-loss trigger must be below the %s (%s)", refName, refText)
		}
		return nil
	}
	if t.tp != nil && t.tp.Cmp(ref) >= 0 {
		return fmt.Errorf("for a short position the take-profit trigger must be below the %s (%s)", refName, refText)
	}
	if t.sl != nil && t.sl.Cmp(ref) <= 0 {
		return fmt.Errorf("for a short position the stop-loss trigger must be above the %s (%s)", refName, refText)
	}
	return nil
}

func (t tpslSpec) checkTicks(inst okx.Instrument) error {
	for _, p := range []struct {
		n    *big.Rat
		what string
	}{{t.tp, "take_profit_trigger_price"}, {t.sl, "stop_loss_trigger_price"}} {
		if p.n != nil {
			if err := checkTick(inst, p.n, p.what); err != nil {
				return err
			}
		}
	}
	return nil
}

type placeOrderInput struct {
	Plan              *entryPlan `json:"plan,omitempty" jsonschema:"required for new or increased exposure. Must reflect the user-approved risk plan"`
	Closes            string     `json:"closes,omitempty" jsonschema:"Spot buys only, instead of plan: the OKX order ID of an executed Spot sell of the same pair within 90 days that this buy closes. Buys closing one sale may total at most its proceeds net of fees"`
	Instrument        string     `json:"instrument" jsonschema:"OKX instrument ID: BTC-USDT for Spot, BTC-USDT-SWAP for a USDT-margined perpetual swap"`
	Side              string     `json:"side" jsonschema:"buy or sell"`
	OrderType         string     `json:"order_type" jsonschema:"market, limit, post_only (a limit order that only adds liquidity), fok (fill or kill) or ioc (immediate or cancel)"`
	Size              string     `json:"size" jsonschema:"Spot: quantity of the base asset (BTC in BTC-USDT), or of the quote asset for a market order with size_unit quote. Swaps: number of contracts; get_instrument gives the contract value"`
	SizeUnit          string     `json:"size_unit,omitempty" jsonschema:"Spot market orders only: base (default) or quote, for example to spend 100 USDT"`
	Price             string     `json:"price,omitempty" jsonschema:"limit price in the quote asset; required except for market orders"`
	PositionSide      string     `json:"position_side,omitempty" jsonschema:"swaps in long/short position mode only: long or short. buy+long opens or adds to a long, sell+long closes it; sell+short opens a short, buy+short closes it"`
	MarginMode        string     `json:"margin_mode,omitempty" jsonschema:"swaps only: cross (default) or isolated"`
	ReduceOnly        bool       `json:"reduce_only,omitempty" jsonschema:"swaps in net position mode: the order may only reduce the position, never open or flip it"`
	TakeProfitTrigger string     `json:"take_profit_trigger_price,omitempty" jsonschema:"attach a take-profit that activates once this order fills (orders that open or add to a position only)"`
	TakeProfitPrice   string     `json:"take_profit_order_price,omitempty" jsonschema:"limit price when the take-profit triggers; omit for a market order"`
	StopLossTrigger   string     `json:"stop_loss_trigger_price,omitempty" jsonschema:"attach a stop-loss that activates once this order fills"`
	StopLossPrice     string     `json:"stop_loss_order_price,omitempty" jsonschema:"limit price when the stop-loss triggers; omit for a market order"`
	TriggerPriceType  string     `json:"trigger_price_type,omitempty" jsonschema:"price that triggers an attached take-profit or stop-loss: last (default), mark or index"`
	Tag               string     `json:"tag,omitempty" jsonschema:"optional strategy tag kept in the local order journal, such as T-ARB-4: letters, digits, - _ or ., up to 48. OKX receives its letters and digits, cut to 16"`
}

var orderTypes = map[string]bool{"market": true, "limit": true, "post_only": true, "fok": true, "ioc": true}

type preparedOrder struct {
	ref     *big.Rat
	request okx.OrderRequest
	result  OrderResult
	inst    okx.Instrument
	cfg     okx.AccountConfig
	value   *big.Rat
	tag     string
}

// Validation and estimation only. A batch shares the permission check for its one write.
func (s *service) prepareOrder(ctx context.Context, in placeOrderInput, checked *okx.AccountConfig) (preparedOrder, error) {
	var zero preparedOrder
	instID, err := parseInstrument(in.Instrument)
	if err != nil {
		return zero, err
	}
	side := strings.ToLower(strings.TrimSpace(in.Side))
	if side != "buy" && side != "sell" {
		return zero, fmt.Errorf("side must be buy or sell")
	}
	ordType := strings.ToLower(strings.TrimSpace(in.OrderType))
	if !orderTypes[ordType] {
		return zero, fmt.Errorf("order_type must be market, limit, post_only, fok or ioc")
	}
	size, sizeText, err := positiveDecimal("size", in.Size)
	if err != nil {
		return zero, err
	}
	tag, okxTag, err := journal.ParseTag(in.Tag)
	if err != nil {
		return zero, err
	}
	var price *big.Rat
	var priceText string
	if ordType == "market" {
		if strings.TrimSpace(in.Price) != "" {
			return zero, fmt.Errorf("a market order takes no price; use a limit order to set one")
		}
	} else if price, priceText, err = positiveDecimal("price", in.Price); err != nil {
		return zero, fmt.Errorf("%w (required for %s orders)", err, ordType)
	}
	unit := strings.ToLower(strings.TrimSpace(in.SizeUnit))
	switch unit {
	case "":
		unit = unitBase
	case unitBase, unitQuote:
	default:
		return zero, fmt.Errorf("size_unit must be base or quote")
	}
	tpsl, err := parseTPSL(in.TakeProfitTrigger, in.TakeProfitPrice, in.StopLossTrigger, in.StopLossPrice, in.TriggerPriceType)
	if err != nil {
		return zero, err
	}
	marginMode := strings.ToLower(strings.TrimSpace(in.MarginMode))
	posSide := strings.ToLower(strings.TrimSpace(in.PositionSide))

	var cfg okx.AccountConfig
	if checked == nil {
		cfg, err = s.requireTradeKey(ctx)
		if err != nil {
			return zero, err
		}
	} else {
		cfg = *checked
	}
	inst, err := s.tradableInstrument(ctx, instID)
	if err != nil {
		return zero, err
	}
	if inst.State == "post_only" && ordType != "post_only" {
		return zero, fmt.Errorf("%s accepts only post_only orders right now", instID)
	}

	req := okx.OrderRequest{InstID: instID, Side: side, OrdType: ordType, Sz: sizeText, Px: priceText, ClOrdID: newClientOrderID(), Tag: okxTag}
	reducing := false
	switch inst.InstType {
	case okx.InstSpot:
		if marginMode != "" || posSide != "" || in.ReduceOnly {
			return zero, fmt.Errorf("margin_mode, position_side and reduce_only apply to swaps only")
		}
		req.TdMode = spotTradeMode(cfg)
		if unit == unitQuote && ordType != "market" {
			return zero, fmt.Errorf("size_unit quote is only for market orders; a limit order's size is in %s", inst.BaseCcy)
		}
		if ordType == "market" {
			req.TgtCcy, req.BanAmend = "base_ccy", true
			if unit == unitQuote {
				req.TgtCcy = "quote_ccy"
			}
		}
		if tpsl.any() && side != "buy" {
			return zero, fmt.Errorf("on Spot, a take-profit or stop-loss can be attached to a buy order only; to protect a holding use place_tp_sl")
		}
	case okx.InstSwap:
		if cfg.AcctLv == okx.AcctSpot {
			return zero, fmt.Errorf("the account is in Spot mode, which cannot trade perpetual swaps; switch to Futures mode (or a margin mode) on OKX first")
		}
		if unit != unitBase {
			return zero, fmt.Errorf("swap sizes are in contracts; size_unit applies to Spot market orders only")
		}
		switch marginMode {
		case "", "cross":
			req.TdMode = "cross"
		case "isolated":
			req.TdMode = "isolated"
		default:
			return zero, fmt.Errorf("margin_mode must be cross or isolated")
		}
		if longShort(cfg) {
			if posSide != "long" && posSide != "short" {
				return zero, fmt.Errorf("the account is in long/short position mode: pass position_side long or short " +
					"(buy+long opens a long and sell+long closes it; sell+short opens a short and buy+short closes it)")
			}
			req.PosSide = posSide
			reducing = (side == "sell" && posSide == "long") || (side == "buy" && posSide == "short")
			if in.ReduceOnly && !reducing {
				return zero, fmt.Errorf("in long/short mode an order reduces a position when it is sell+long or buy+short; this one opens or adds")
			}
		} else {
			if posSide != "" && posSide != "net" {
				return zero, fmt.Errorf("the account is in net position mode: leave position_side empty and use reduce_only to only reduce a position")
			}
			req.ReduceOnly, reducing = in.ReduceOnly, in.ReduceOnly
		}
		if tpsl.any() && reducing {
			return zero, fmt.Errorf("attach a take-profit or stop-loss to an order that opens or adds to a position; for an open position use place_tp_sl")
		}
	}
	if unit == unitBase {
		if err := checkSize(inst, size, "size"); err != nil {
			return zero, err
		}
	}
	if price != nil {
		if err := checkTick(inst, price, "price"); err != nil {
			return zero, err
		}
	}

	m, err := s.market(ctx)
	if err != nil {
		return zero, err
	}
	ref := price
	if ref == nil {
		if ref, err = s.lastPrice(ctx, instID); err != nil {
			return zero, err
		}
	}
	result := s.newResult("placed", instID)
	value := notionalUSDT(m.graph, inst, size, ref, unit)
	if err := s.checkLimit(&result, value, reducing); err != nil {
		return zero, err
	}
	if tpsl.any() {
		refName := "limit price"
		if price == nil {
			refName = "last price"
		}
		if err := tpsl.checkDirection(side == "buy", ref, refName); err != nil {
			return zero, err
		}
		if err := tpsl.checkTicks(inst); err != nil {
			return zero, err
		}
		// The client ID passes to the TP/SL order, which links its fills to this order's tag.
		attach := okx.AttachAlgoRequest{AttachAlgoClOrdID: req.ClOrdID + "a", TpTriggerPx: tpsl.tpText, TpOrdPx: tpsl.tpOrdPrice, SlTriggerPx: tpsl.slText, SlOrdPx: tpsl.slOrdPrice}
		if tpsl.tp != nil {
			attach.TpTriggerPxType = tpsl.triggerType
		}
		if tpsl.sl != nil {
			attach.SlTriggerPxType = tpsl.triggerType
		}
		req.AttachAlgoOrds = []okx.AttachAlgoRequest{attach}
	}

	if ordType == "market" {
		result.Notes = append(result.Notes, "a market order fills at the prices available; the estimated value used the last price")
	}
	if tpsl.any() {
		result.Notes = append(result.Notes, "the attached take-profit / stop-loss becomes active once the order fills, and is dropped if it is canceled before any fill")
	}
	s.tradingNotes(&result, cfg, inst.InstType == okx.InstSpot)
	result.Tag = tag
	return preparedOrder{ref: ref, request: req, result: result, inst: inst, cfg: cfg, value: value, tag: tag}, nil
}

func (s *service) orderRisk(o preparedOrder, p *entryPlan) (*big.Rat, error) {
	if !o.increasesRisk() {
		return new(big.Rat), nil
	}
	var stops []okx.AttachedAlgo
	for _, a := range o.request.AttachAlgoOrds {
		stops = append(stops, okx.AttachedAlgo{SlTriggerPx: okx.Text(a.SlTriggerPx), SlOrdPx: okx.Text(a.SlOrdPx)})
	}
	return s.planRisk(p, o.inst, o.request.Side, decimal(okx.Text(o.request.Sz)), o.ref, o.value, stops...)
}
func (s *service) placeOrder(ctx context.Context, _ *mcp.CallToolRequest, in placeOrderInput) (_ *mcp.CallToolResult, _ OrderResult, failure error) {
	sent := false
	defer s.auditRefusal("place_order", &sent, &failure)
	var zero OrderResult
	order, err := s.prepareOrder(ctx, in, nil)
	if err != nil {
		return nil, zero, err
	}
	var ticket *closeTicket
	if strings.TrimSpace(in.Closes) != "" {
		if ticket, err = s.checkClose(ctx, order, in.Closes, "order", order.request.ClOrdID, in.Plan); err != nil {
			return nil, zero, err
		}
		defer ticket.release()
	} else if _, err = s.orderRisk(order, in.Plan); err != nil {
		return nil, zero, err
	}
	if order.spotBuy() {
		release, err := s.checkBudgets(ctx, order.cfg.UID, []budgetBuy{{tag: order.tag, closes: ticket != nil, value: order.value}})
		if err != nil {
			return nil, zero, err
		}
		defer release()
	}
	req, result := order.request, order.result
	instID := req.InstID
	if err := s.checkDrawdown(ctx, order.cfg.UID, order.increasesRisk()); err != nil {
		return nil, zero, err
	}
	if ticket != nil {
		if err := ticket.record(); err != nil {
			return nil, zero, err
		}
		result.Closes = ticket.rec.Sale
	}
	jt, err := s.journalIntent(ctx, "place_order", order.cfg.UID, order.increasesRisk(), order.journalRow("place_order", in.Plan, in.Closes, s.opts.Now().UnixMilli()))
	if err != nil {
		return nil, zero, err
	}
	sent = true
	ack, err := s.ex.PlaceOrder(ctx, req)
	if err != nil {
		jt.failed(ctx, 0, err)
		return nil, zero, orderFailure("place the order", instID, req.ClOrdID, err)
	}
	jt.accepted(ctx, 0, ack.OrdID, "live")
	result.OrderID, result.ClientOrderID = ack.OrdID, req.ClOrdID
	s.attachOrderState(ctx, &result, instID, ack.OrdID, "")
	jt.annotate(&result)
	return nil, result, nil
}

type amendOrderInput struct {
	Plan          *entryPlan `json:"plan,omitempty" jsonschema:"required for new or increased exposure. Must reflect the user-approved risk plan"`
	Instrument    string     `json:"instrument" jsonschema:"OKX instrument ID of the order"`
	OrderID       string     `json:"order_id,omitempty" jsonschema:"OKX order ID (ordId), from get_open_orders or place_order"`
	ClientOrderID string     `json:"client_order_id,omitempty" jsonschema:"client order ID; used when order_id is empty"`
	NewSize       string     `json:"new_size,omitempty" jsonschema:"new total size, including what has already filled, in the order's size unit"`
	NewPrice      string     `json:"new_price,omitempty" jsonschema:"new limit price"`
}

func (s *service) amendOrder(ctx context.Context, _ *mcp.CallToolRequest, in amendOrderInput) (_ *mcp.CallToolResult, _ OrderResult, failure error) {
	sent := false
	defer s.auditRefusal("amend_order", &sent, &failure)
	var zero OrderResult
	instID, ordID, clOrdID, err := parseOrderRef(orderInput{Instrument: in.Instrument, OrderID: in.OrderID, ClientOrderID: in.ClientOrderID})
	if err != nil {
		return nil, zero, err
	}
	newSize, newSizeText, err := optionalDecimal("new_size", in.NewSize)
	if err != nil {
		return nil, zero, err
	}
	newPrice, newPriceText, err := optionalDecimal("new_price", in.NewPrice)
	if err != nil {
		return nil, zero, err
	}
	if newSize == nil && newPrice == nil {
		return nil, zero, fmt.Errorf("pass new_size, new_price or both")
	}

	cfg, err := s.requireTradeKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	inst, err := s.tradableInstrument(ctx, instID)
	if err != nil {
		return nil, zero, err
	}
	current, err := s.ex.OrderDetails(ctx, instID, ordID, clOrdID)
	if err != nil {
		return nil, zero, fmt.Errorf("order: %w", err)
	}
	if current.State != "live" && current.State != "partially_filled" {
		return nil, zero, fmt.Errorf("the order is %s; only open orders can be amended", current.State)
	}
	if newPrice != nil && current.OrdType == "market" {
		return nil, zero, fmt.Errorf("a market order has no price to amend")
	}
	unit := sizeUnit(current.InstType, current.TgtCcy)
	size, price := decimal(current.Sz), decimal(current.Px)
	if newSize != nil {
		if filled := decimal(current.AccFillSz); filled != nil && newSize.Cmp(filled) <= 0 {
			return nil, zero, fmt.Errorf("new_size is the total size, and must be above the %s already filled", portfolio.FormatRate(filled))
		}
		if unit != unitQuote {
			if err := checkSize(inst, newSize, "new_size"); err != nil {
				return nil, zero, err
			}
		}
		size = newSize
	}
	if newPrice != nil {
		if err := checkTick(inst, newPrice, "new_price"); err != nil {
			return nil, zero, err
		}
		price = newPrice
	}
	reducing := inst.InstType == okx.InstSwap && (isTrue(current.ReduceOnly) ||
		(current.Side == "sell" && current.PosSide == "long") || (current.Side == "buy" && current.PosSide == "short"))
	m, err := s.market(ctx)
	if err != nil {
		return nil, zero, err
	}
	result := s.newResult("amended", instID)
	if err := s.checkLimit(&result, notionalUSDT(m.graph, inst, size, price, unit), reducing); err != nil {
		return nil, zero, err
	}
	oldSize := decimal(current.Sz)
	shrinks := newSize != nil && oldSize != nil && newSize.Cmp(oldSize) < 0 && newPrice == nil
	req := okx.AmendRequest{InstID: instID, OrdID: current.OrdID, NewSz: newSizeText, NewPx: newPriceText, ReqID: newClientOrderID()}
	increasing := !shrinks && !reducing && !cashExit(cfg, current.TdMode, current.Side)
	if increasing {
		stops := append([]okx.AttachedAlgo{{SlTriggerPx: current.SlTriggerPx, SlOrdPx: current.SlOrdPx}}, current.AttachAlgoOrds...)
		if _, err := s.planRisk(in.Plan, inst, current.Side, size, price, notionalUSDT(m.graph, inst, size, price, unit), stops...); err != nil {
			return nil, zero, err
		}
		// The budget sees what the amendment adds to an open Spot buy;
		// one that adds nothing is not checked.
		added := new(big.Rat)
		if after, before := notionalUSDT(m.graph, inst, size, price, unit), notionalUSDT(m.graph, inst, decimal(current.Sz), decimal(current.Px), unit); after != nil && before != nil {
			added.Sub(after, before)
		}
		if inst.InstType == okx.InstSpot && current.Side == "buy" && added.Sign() > 0 {
			release, err := s.checkBudgets(ctx, cfg.UID, []budgetBuy{{tag: string(current.Tag), value: added, orderID: current.OrdID}})
			if err != nil {
				return nil, zero, err
			}
			defer release()
		}
	}
	if err := s.checkDrawdown(ctx, cfg.UID, increasing); err != nil {
		return nil, zero, err
	}
	change := fmt.Sprintf("size %s -> %s, price %s -> %s", current.Sz, firstNonEmpty(newSizeText, string(current.Sz)), current.Px, firstNonEmpty(newPriceText, string(current.Px)))
	var journalErr error
	if err := s.journalChange(ctx, cfg.UID, "order", journal.FromOrder(current), datastore.OrderChange{}, "amend", change); err != nil {
		if increasing {
			return nil, zero, fmt.Errorf("order journal unavailable, nothing was sent: %v. An amendment that adds to a position waits for the journal", err)
		}
		journalErr = err
		s.logJournalFailure("amend_order", err)
	}
	sent = true
	ack, err := s.ex.AmendOrder(ctx, req)
	if err != nil {
		_ = s.journalChange(ctx, cfg.UID, "order", journal.FromOrder(current), datastore.OrderChange{}, "amend_failed", err.Error())
		return nil, zero, orderFailure("amend the order", instID, current.ClOrdID, err)
	}
	if journalErr == nil {
		journalErr = s.journalChange(ctx, cfg.UID, "order", journal.FromOrder(current), datastore.OrderChange{Size: newSizeText, Price: newPriceText}, "amended", change)
	}
	result.OrderID, result.ClientOrderID = firstNonEmpty(ack.OrdID, current.OrdID), current.ClOrdID
	s.attachOrderState(ctx, &result, instID, result.OrderID, "")
	result.Notes = append(result.Notes, "OKX applies amendments asynchronously; if the order does not show the new size or price yet, check get_order again")
	s.tradingNotes(&result, cfg, inst.InstType == okx.InstSpot)
	(&journalTicket{err: journalErr}).annotate(&result)
	return nil, result, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func (s *service) cancelOrder(ctx context.Context, _ *mcp.CallToolRequest, in orderInput) (*mcp.CallToolResult, OrderResult, error) {
	var zero OrderResult
	instID, ordID, clOrdID, err := parseOrderRef(in)
	if err != nil {
		return nil, zero, err
	}
	cfg, err := s.requireTradeKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	ack, err := s.ex.CancelOrder(ctx, okx.CancelRequest{InstID: instID, OrdID: ordID, ClOrdID: clOrdID})
	if err != nil {
		return nil, zero, orderFailure("cancel the order", instID, "", err)
	}
	result := s.newResult("canceled", instID)
	result.LimitApplies = false
	result.OrderID, result.ClientOrderID = firstNonEmpty(ack.OrdID, ordID), firstNonEmpty(ack.ClOrdID, clOrdID)
	s.attachOrderState(ctx, &result, instID, result.OrderID, result.ClientOrderID)
	// Journaled after the request: a cancellation never waits for the journal.
	seen := datastore.JournalOrder{Kind: "order", OrderID: result.OrderID, ClientID: result.ClientOrderID, Instrument: instID, InstType: instTypeOf(instID), Tool: "okx"}
	state := ""
	if result.Order != nil {
		state, seen.Side, seen.OrdType, seen.Size, seen.Price = result.Order.State, result.Order.Side, result.Order.Type, result.Order.Size, result.Order.Price
	}
	seen.State = firstNonEmpty(state, "live")
	if err := s.journalChange(ctx, cfg.UID, "order", seen, datastore.OrderChange{State: state}, "cancel", state); err != nil {
		s.logJournalFailure("cancel_order", err)
		(&journalTicket{err: err}).annotate(&result)
	}
	return nil, result, nil
}

// findPosition returns the one open position of instID that matches the
// optional filters.
func (s *service) findPosition(ctx context.Context, instID, posSide, mgnMode string) (okx.Position, error) {
	positions, err := s.ex.Positions(ctx)
	if err != nil {
		return okx.Position{}, fmt.Errorf("positions: %w", err)
	}
	var matches []okx.Position
	var seen []string
	for _, p := range positions {
		if pos := decimal(p.Pos); p.InstID != instID || pos == nil || pos.Sign() == 0 {
			continue
		}
		seen = append(seen, p.PosSide+" "+p.MgnMode)
		if (posSide == "" || p.PosSide == posSide) && (mgnMode == "" || p.MgnMode == mgnMode) {
			matches = append(matches, p)
		}
	}
	switch {
	case len(matches) == 1:
		return matches[0], nil
	case len(seen) == 0:
		return okx.Position{}, fmt.Errorf("there is no open %s position", instID)
	case len(matches) == 0:
		return okx.Position{}, fmt.Errorf("no open %s position matches; the open ones are: %s", instID, strings.Join(seen, ", "))
	}
	return okx.Position{}, fmt.Errorf("several %s positions are open (%s); pass position_side and/or margin_mode", instID, strings.Join(seen, ", "))
}

// positionIsLong reads a derivatives position's direction.
func positionIsLong(p okx.Position) bool {
	switch p.PosSide {
	case "long":
		return true
	case "short":
		return false
	}
	pos := decimal(p.Pos)
	return pos != nil && pos.Sign() > 0
}

func parsePositionFilters(posSide, mgnMode string) (string, string, error) {
	posSide, mgnMode = strings.ToLower(strings.TrimSpace(posSide)), strings.ToLower(strings.TrimSpace(mgnMode))
	if posSide != "" && posSide != "long" && posSide != "short" && posSide != "net" {
		return "", "", fmt.Errorf("position_side must be long, short or net")
	}
	if mgnMode != "" && mgnMode != "cross" && mgnMode != "isolated" {
		return "", "", fmt.Errorf("margin_mode must be cross or isolated")
	}
	return posSide, mgnMode, nil
}

type tpslInput struct {
	Instrument        string `json:"instrument" jsonschema:"BTC-USDT-SWAP to protect a perpetual swap position, or BTC-USDT to protect a Spot holding"`
	PositionSide      string `json:"position_side,omitempty" jsonschema:"swaps: long or short, which position to protect when both are open (long/short mode)"`
	MarginMode        string `json:"margin_mode,omitempty" jsonschema:"swaps: cross or isolated, when the instrument has positions in both"`
	Size              string `json:"size,omitempty" jsonschema:"Spot: quantity of the base asset to sell (required). Swaps: contracts to close; omit to close the whole position"`
	TakeProfitTrigger string `json:"take_profit_trigger_price,omitempty"`
	TakeProfitPrice   string `json:"take_profit_order_price,omitempty" jsonschema:"limit price when the take-profit triggers; omit for a market order"`
	StopLossTrigger   string `json:"stop_loss_trigger_price,omitempty"`
	StopLossPrice     string `json:"stop_loss_order_price,omitempty" jsonschema:"limit price when the stop-loss triggers; omit for a market order"`
	TriggerPriceType  string `json:"trigger_price_type,omitempty" jsonschema:"price that triggers: last (default), mark or index"`
	Tag               string `json:"tag,omitempty" jsonschema:"optional strategy tag kept in the local order journal, such as T-ARB-4: letters, digits, - _ or ., up to 48. OKX receives its letters and digits, cut to 16"`
}

func (s *service) placeTPSL(ctx context.Context, _ *mcp.CallToolRequest, in tpslInput) (_ *mcp.CallToolResult, _ OrderResult, failure error) {
	sent := false
	defer s.auditRefusal("place_tp_sl", &sent, &failure)
	var zero OrderResult
	instID, err := parseInstrument(in.Instrument)
	if err != nil {
		return nil, zero, err
	}
	tpsl, err := parseTPSL(in.TakeProfitTrigger, in.TakeProfitPrice, in.StopLossTrigger, in.StopLossPrice, in.TriggerPriceType)
	if err != nil {
		return nil, zero, err
	}
	if !tpsl.any() {
		return nil, zero, fmt.Errorf("pass take_profit_trigger_price, stop_loss_trigger_price or both")
	}
	size, sizeText, err := optionalDecimal("size", in.Size)
	if err != nil {
		return nil, zero, err
	}
	posSide, mgnMode, err := parsePositionFilters(in.PositionSide, in.MarginMode)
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
	inst, err := s.tradableInstrument(ctx, instID)
	if err != nil {
		return nil, zero, err
	}
	if err := tpsl.checkTicks(inst); err != nil {
		return nil, zero, err
	}
	m, err := s.market(ctx)
	if err != nil {
		return nil, zero, err
	}
	req := okx.AlgoOrderRequest{InstID: instID, OrdType: "conditional", Sz: sizeText, AlgoClOrdID: newClientOrderID(), Tag: okxTag,
		TpTriggerPx: tpsl.tpText, TpOrdPx: tpsl.tpOrdPrice, SlTriggerPx: tpsl.slText, SlOrdPx: tpsl.slOrdPrice}
	if tpsl.tp != nil && tpsl.sl != nil {
		req.OrdType = "oco"
	}
	if tpsl.tp != nil {
		req.TpTriggerPxType = tpsl.triggerType
	}
	if tpsl.sl != nil {
		req.SlTriggerPxType = tpsl.triggerType
	}
	result := s.newResult("placed", instID)

	switch inst.InstType {
	case okx.InstSpot:
		if size == nil {
			return nil, zero, fmt.Errorf("size is required for a Spot take-profit or stop-loss: the quantity of %s to sell", inst.BaseCcy)
		}
		if posSide != "" || mgnMode != "" {
			return nil, zero, fmt.Errorf("position_side and margin_mode apply to swaps only")
		}
		if err := checkSize(inst, size, "size"); err != nil {
			return nil, zero, err
		}
		last, err := s.lastPrice(ctx, instID)
		if err != nil {
			return nil, zero, err
		}
		if err := tpsl.checkDirection(true, last, "last price"); err != nil {
			return nil, zero, err
		}
		req.Side, req.TdMode, req.TgtCcy = "sell", spotTradeMode(cfg), "base_ccy"
		// Valued at the higher trigger, the most the sale can be worth.
		trigger := tpsl.sl
		if tpsl.tp != nil {
			trigger = tpsl.tp
		}
		if err := s.checkLimit(&result, notionalUSDT(m.graph, inst, size, trigger, unitBase), false); err != nil {
			return nil, zero, err
		}
	case okx.InstSwap:
		p, err := s.findPosition(ctx, instID, posSide, mgnMode)
		if err != nil {
			return nil, zero, err
		}
		long := positionIsLong(p)
		mark := firstPositive(decimal(p.MarkPx), decimal(p.Last))
		if mark == nil {
			return nil, zero, fmt.Errorf("OKX reports no mark price for the %s position", instID)
		}
		if err := tpsl.checkDirection(long, mark, "mark price"); err != nil {
			return nil, zero, err
		}
		held := new(big.Rat).Abs(decimal(p.Pos))
		req.Side, req.TdMode = "buy", p.MgnMode
		if long {
			req.Side = "sell"
		}
		if longShort(cfg) {
			req.PosSide = p.PosSide
		} else {
			req.ReduceOnly = true
		}
		if size == nil {
			req.CloseFraction, size = "1", held
		} else {
			if err := checkSize(inst, size, "size"); err != nil {
				return nil, zero, err
			}
			if size.Cmp(held) > 0 {
				return nil, zero, fmt.Errorf("size (%s contracts) is larger than the position (%s contracts)", sizeText, portfolio.FormatRate(held))
			}
		}
		// Closing orders only reduce risk: no per-order limit.
		if err := s.checkLimit(&result, notionalUSDT(m.graph, inst, size, mark, unitContracts), true); err != nil {
			return nil, zero, err
		}
	}

	if inst.InstType == okx.InstSpot && !cashExit(cfg, req.TdMode, req.Side) {
		return nil, zero, fmt.Errorf("Spot protection requires cash mode without borrowing")
	}
	// Protection only reduces: it is never held back by the journal.
	jt, _ := s.journalIntent(ctx, "place_tp_sl", cfg.UID, false, algoRow("place_tp_sl", tag, inst, req, "", s.opts.Now().UnixMilli()))
	sent = true
	ack, err := s.ex.PlaceAlgoOrder(ctx, req)
	if err != nil {
		jt.failed(ctx, 0, err)
		return nil, zero, orderFailure("place the take-profit / stop-loss", instID, "", err)
	}
	jt.accepted(ctx, 0, ack.AlgoID, "live")
	jt.annotate(&result)
	result.Tag = tag
	result.AlgoID, result.ClientOrderID = ack.AlgoID, req.AlgoClOrdID
	view := OrderView{Kind: "algo", Instrument: instID, InstrumentType: inst.InstType, OrderID: ack.AlgoID, ClientOrderID: req.AlgoClOrdID,
		Side: req.Side, PositionSide: req.PosSide, Type: req.OrdType, State: "live", TradeMode: req.TdMode, Size: req.Sz,
		SizeUnit: sizeUnit(inst.InstType, req.TgtCcy), TakeProfit: tpsl.tpText, TakeProfitPrice: tpsl.tpOrdPrice,
		StopLoss: tpsl.slText, StopLossPrice: tpsl.slOrdPrice, ReduceOnly: req.ReduceOnly, ClosePosition: req.CloseFraction == "1"}
	result.Order = &view
	if req.OrdType == "oco" {
		result.Notes = append(result.Notes, "one-cancels-the-other: when the take-profit or the stop-loss triggers, the other is canceled")
	}
	if req.CloseFraction == "1" {
		result.Notes = append(result.Notes, "closes the whole position when triggered, whatever its size is then")
	}
	s.tradingNotes(&result, cfg, inst.InstType == okx.InstSpot)
	return nil, result, nil
}

type cancelAlgoInput struct {
	Instrument string `json:"instrument" jsonschema:"OKX instrument ID of the algo order"`
	AlgoID     string `json:"algo_id" jsonschema:"the algo order's ID (order_id of an algo order in get_open_orders)"`
}

func (s *service) cancelAlgoOrder(ctx context.Context, _ *mcp.CallToolRequest, in cancelAlgoInput) (*mcp.CallToolResult, OrderResult, error) {
	var zero OrderResult
	instID, err := parseInstrument(in.Instrument)
	if err != nil {
		return nil, zero, err
	}
	algoID := strings.TrimSpace(in.AlgoID)
	if !orderIDPattern.MatchString(algoID) {
		return nil, zero, fmt.Errorf("algo_id must be the algo order's ID (letters and digits)")
	}
	cfg, err := s.requireTradeKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	ack, err := s.ex.CancelAlgoOrder(ctx, okx.CancelAlgoRequest{InstID: instID, AlgoID: algoID})
	if err != nil {
		return nil, zero, orderFailure("cancel the algo order", instID, "", err)
	}
	result := s.newResult("canceled", instID)
	result.AlgoID = firstNonEmpty(ack.AlgoID, algoID)
	// Journaled after the request; an algo order unknown to the journal is left to the next sync.
	if err := s.journalChange(ctx, cfg.UID, "algo", datastore.JournalOrder{OrderID: result.AlgoID}, datastore.OrderChange{State: "canceled"}, "cancel", ""); err != nil {
		s.logJournalFailure("cancel_algo_order", err)
		(&journalTicket{err: err}).annotate(&result)
	}
	return nil, result, nil
}

type closePositionInput struct {
	Instrument        string `json:"instrument" jsonschema:"OKX instrument ID of the position, such as BTC-USDT-SWAP"`
	PositionSide      string `json:"position_side,omitempty" jsonschema:"long or short, when both are open (long/short mode)"`
	MarginMode        string `json:"margin_mode,omitempty" jsonschema:"cross or isolated, when the instrument has positions in both"`
	CancelCloseOrders bool   `json:"cancel_pending_close_orders,omitempty" jsonschema:"also cancel pending orders that would close this position"`
	Tag               string `json:"tag,omitempty" jsonschema:"optional strategy tag kept in the local order journal, such as T-ARB-4: letters, digits, - _ or ., up to 48. OKX receives its letters and digits, cut to 16"`
}

func (s *service) closePosition(ctx context.Context, _ *mcp.CallToolRequest, in closePositionInput) (*mcp.CallToolResult, OrderResult, error) {
	var zero OrderResult
	instID, err := parseInstrument(in.Instrument)
	if err != nil {
		return nil, zero, err
	}
	if t := instTypeOf(instID); t != okx.InstSwap && t != okx.InstFutures {
		return nil, zero, fmt.Errorf("close_position closes perpetual swap and futures positions; to sell a Spot holding use place_order")
	}
	posSide, mgnMode, err := parsePositionFilters(in.PositionSide, in.MarginMode)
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
	p, err := s.findPosition(ctx, instID, posSide, mgnMode)
	if err != nil {
		return nil, zero, err
	}
	req := okx.ClosePositionRequest{InstID: instID, MgnMode: p.MgnMode, AutoCxl: in.CancelCloseOrders, ClOrdID: newClientOrderID(), Tag: okxTag}
	if longShort(cfg) {
		req.PosSide = p.PosSide
	}
	result := s.newResult("closing", instID)
	result.LimitApplies = false
	if inst, err := s.lookupInstrument(ctx, instID); err == nil {
		if m, err := s.market(ctx); err == nil {
			if v := notionalUSDT(m.graph, inst, new(big.Rat).Abs(decimal(p.Pos)), decimal(p.MarkPx), unitContracts); v != nil {
				result.EstimatedValueUSDT = fixed(v, 2)
			}
		}
	}
	// A close only reduces: it is never held back by the journal.
	now := s.opts.Now().UnixMilli()
	jt, _ := s.journalIntent(ctx, "close_position", cfg.UID, false, datastore.JournalOrder{Kind: "order", ClientID: req.ClOrdID, Instrument: instID,
		InstType: instTypeOf(instID), Tool: "close_position", Tag: tag, OKXTag: okxTag, PosSide: req.PosSide, OrdType: "market",
		Size: string(p.Pos), SizeUnit: unitContracts, ReduceOnly: true, State: "pending", CreatedMS: now, UpdatedMS: now})
	ack, err := s.ex.ClosePosition(ctx, req)
	if err != nil {
		jt.failed(ctx, 0, err)
		return nil, zero, orderFailure("close the position", instID, req.ClOrdID, err)
	}
	result.ClientOrderID = firstNonEmpty(ack.ClOrdID, req.ClOrdID)
	s.attachOrderState(ctx, &result, instID, "", result.ClientOrderID)
	state := "live"
	if result.Order != nil && result.Order.State != "" {
		state = result.Order.State
	}
	jt.accepted(ctx, 0, result.OrderID, state)
	jt.annotate(&result)
	result.Tag = tag
	result.Notes = append(result.Notes, "the position is closed with a market order at the prices available")
	return nil, result, nil
}

func registerTradingTools(server *mcp.Server, s *service) {
	destructive, openWorld := true, true
	annotations := func(title string) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{Title: title, DestructiveHint: &destructive, OpenWorldHint: &openWorld}
	}
	limit := portfolio.FormatDecimal(s.maxOrder(), 2)
	where := "the user's OKX account"
	if s.opts.Demo {
		where = "the user's OKX demo-trading account (simulated funds)"
	}
	mcp.AddTool(server, &mcp.Tool{
		Name:        "place_trailing_stop",
		Description: "Protect a Spot holding or reduce a linear swap position with a trailing stop. Specify a fractional callback or a price distance and optional activation price. Only after explicit user confirmation. This changes " + where + ".",
		Annotations: annotations("place trailing stop"),
	}, s.placeTrailingStop)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "place_trigger_order",
		Description: "Place a standalone Spot or linear perpetual trigger with an explicit threshold and market or limit execution. Each new exposure requires a user-approved plan, or closes for a Spot stop-buy that closes an executed sale. Only after explicit user confirmation. This changes " + where + ".",
		Annotations: annotations("place trigger order"),
	}, s.placeTriggerOrder)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "place_batch_orders",
		Description: "Submit up to 20 regular orders in one request. Check each status and never resubmit a whole batch on partial success. Each new exposure requires a user-approved plan. Only after explicit user confirmation. This changes " + where + ".",
		Annotations: annotations("place batch orders"),
	}, s.placeBatchOrders)
	if s.opts.MaxLeverage > 0 {
		mcp.AddTool(server, &mcp.Tool{Name: "set_leverage", Description: "Change isolated leverage for one linear swap on " + where + ". Only after get_leverage and explicit user confirmation of the environment, instrument, side and change. Never retry automatically.", Annotations: annotations("Change OKX isolated leverage")}, s.setLeverage)
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "place_order",
		Description: "Place a buy or sell order on " + where + ": Spot pairs (BTC-USDT) or linear perpetual swaps (BTC-USDT-SWAP), " +
			"market, limit, post-only, FOK or IOC, optionally with a take-profit and stop-loss that activate when it fills. " +
			"Sizes are in the base asset for Spot and in contracts for swaps (see get_instrument). Every Spot order and every swap " +
			"order that opens or adds to a position is limited to " + limit + " USDT of estimated value. New exposure requires a user-approved plan; " +
			"a Spot buy that closes an executed Spot sell may name it in closes instead. Only call this when the " +
			"user explicitly asked for this order and confirmed its details. Returns the order's state right after placing it.",
		Annotations: annotations("Place OKX order"),
	}, s.placeOrder)
	mcp.AddTool(server, &mcp.Tool{
		Name: "amend_order",
		Description: "Change the size or limit price of an open order on " + where + ". The new size is the total, including " +
			"what has filled. The per-order limit of " + limit + " USDT applies to the amended order. Changes that may increase exposure require a user-approved plan. Only call this when the user asked for it.",
		Annotations: annotations("Amend OKX order"),
	}, s.amendOrder)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "cancel_order",
		Description: "Cancel one open regular order on " + where + " by order_id or client_order_id. For TP/SL, trigger and trailing orders use cancel_algo_order.",
		Annotations: annotations("Cancel OKX order"),
	}, s.cancelOrder)
	mcp.AddTool(server, &mcp.Tool{
		Name: "place_tp_sl",
		Description: "Place a take-profit and/or stop-loss on " + where + " for an open perpetual swap position (closing part or all " +
			"of it when triggered) or for a cash Spot holding without borrowing (selling the given quantity). With both prices it is one-cancels-the-other. " +
			"Triggers are checked against the mark price (swaps) or last price (Spot). Only call this when the user asked for it.",
		Annotations: annotations("Place OKX take-profit / stop-loss"),
	}, s.placeTPSL)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "cancel_algo_order",
		Description: "Cancel one algo order (take-profit / stop-loss, trigger or trailing stop) on " + where + " by its algo ID from get_open_orders.",
		Annotations: annotations("Cancel OKX algo order"),
	}, s.cancelAlgoOrder)
	mcp.AddTool(server, &mcp.Tool{
		Name: "close_position",
		Description: "Close a whole perpetual swap or futures position on " + where + " with a market order. Only call this when " +
			"the user asked to close that position.",
		Annotations: annotations("Close OKX position"),
	}, s.closePosition)
}
