package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

const (
	maxOrderPages = 5
	maxAlgoPages  = 3
)

// OrderView is one order: a regular order, or an algo order (TP/SL, trigger
// or trailing stop).
type OrderView struct {
	Kind             string  `json:"kind" jsonschema:"order for regular orders; algo for TP/SL (conditional, oco), trigger and trailing-stop orders"`
	Instrument       string  `json:"instrument"`
	InstrumentType   string  `json:"instrument_type" jsonschema:"SPOT, MARGIN, SWAP, FUTURES or OPTION"`
	OrderID          string  `json:"order_id" jsonschema:"the ordId of a regular order or the algoId of an algo order; use it to amend or cancel"`
	ClientOrderID    string  `json:"client_order_id,omitempty"`
	Side             string  `json:"side"`
	PositionSide     string  `json:"position_side,omitempty" jsonschema:"net, long or short (derivatives)"`
	Type             string  `json:"type"`
	State            string  `json:"state"`
	TradeMode        string  `json:"trade_mode,omitempty" jsonschema:"cash, cross or isolated"`
	Price            string  `json:"price,omitempty" jsonschema:"limit price; empty for market orders"`
	Size             string  `json:"size,omitempty"`
	SizeUnit         string  `json:"size_unit,omitempty" jsonschema:"base (base asset), quote (quote asset) or contracts"`
	Filled           string  `json:"filled,omitempty"`
	FilledPct        *string `json:"filled_pct"`
	AvgFillPrice     string  `json:"avg_fill_price,omitempty"`
	Fee              string  `json:"fee,omitempty" jsonschema:"fees paid so far (positive), or a rebate (negative)"`
	FeeAsset         string  `json:"fee_asset,omitempty"`
	TriggerPriceType string  `json:"trigger_price_type,omitempty"`
	TriggerPrice     string  `json:"trigger_price,omitempty" jsonschema:"trigger order: the price that submits the order"`
	TakeProfit       string  `json:"take_profit_trigger,omitempty" jsonschema:"for a regular order, an attached take-profit that activates when the order fills"`
	TakeProfitPrice  string  `json:"take_profit_order_price,omitempty" jsonschema:"-1 means a market order"`
	StopLoss         string  `json:"stop_loss_trigger,omitempty" jsonschema:"for a regular order, an attached stop-loss that activates when the order fills"`
	StopLossPrice    string  `json:"stop_loss_order_price,omitempty" jsonschema:"-1 means a market order"`
	CallbackRatio    string  `json:"callback_ratio,omitempty" jsonschema:"trailing stop: callback as a fraction, 0.05 is 5%"`
	CallbackSpread   string  `json:"callback_spread,omitempty" jsonschema:"trailing stop: callback as a price distance"`
	ActivePrice      string  `json:"activation_price,omitempty"`
	ReduceOnly       bool    `json:"reduce_only"`
	ClosePosition    bool    `json:"close_position" jsonschema:"true when the order closes the whole position when triggered"`
	ValueUSDT        *string `json:"remaining_value_usdt" jsonschema:"estimated USDT value of the unfilled size at the order's price or trigger; null when it cannot be estimated"`
	MarketPrice      *string `json:"market_price" jsonschema:"last traded price of the instrument"`
	DistancePct      *string `json:"distance_from_market_pct" jsonschema:"distance of the limit or trigger price from the market price, in percent; negative means below"`
	TakeProfitPct    *string `json:"take_profit_distance_pct" jsonschema:"distance of the take-profit trigger from the market price, in percent"`
	StopLossPct      *string `json:"stop_loss_distance_pct" jsonschema:"distance of the stop-loss trigger from the market price, in percent"`
	CreatedAt        string  `json:"created_at,omitempty"`

	reference *big.Rat
	remaining *big.Rat
	tp, sl    *big.Rat
}

func (o *OrderView) hideAmounts() {
	o.Size, o.Filled, o.Fee, o.ValueUSDT = "", "", "", nil
}

// OpenOrders is every open order, regular and algo.
type OpenOrders struct {
	GeneratedAt        time.Time   `json:"generated_at"`
	PriceSource        string      `json:"price_source"`
	AmountsHidden      bool        `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	Count              int         `json:"count"`
	TotalRemainingUSDT string      `json:"total_remaining_usdt,omitempty" jsonschema:"estimated USDT value of the unfilled part of all valued regular orders"`
	Orders             []OrderView `json:"orders"`
	Warnings           []string    `json:"warnings" jsonschema:"parts that could not be read; the rest of the result is still valid"`
}

func (o *OpenOrders) HideAmounts() {
	o.AmountsHidden = true
	o.TotalRemainingUSDT = ""
	for i := range o.Orders {
		o.Orders[i].hideAmounts()
	}
}

// sizeUnit is the unit of an order's size. OKX reports tgtCcy on Spot market
// orders, whose size may be in the quote asset.
func sizeUnit(instType, tgtCcy string) string {
	switch instType {
	case okx.InstSpot, okx.InstMargin:
		if tgtCcy == "quote_ccy" {
			return unitQuote
		}
		return unitBase
	}
	return unitContracts
}

func regularOrderView(o okx.Order) OrderView {
	v := OrderView{
		Kind: "order", Instrument: o.InstID, InstrumentType: o.InstType, OrderID: o.OrdID, ClientOrderID: o.ClOrdID,
		Side: o.Side, PositionSide: o.PosSide, Type: o.OrdType, State: o.State, TradeMode: o.TdMode,
		Price: positiveText(o.Px), Size: string(o.Sz), SizeUnit: sizeUnit(o.InstType, o.TgtCcy),
		Filled: string(o.AccFillSz), AvgFillPrice: positiveText(o.AvgPx), ReduceOnly: isTrue(o.ReduceOnly),
		FeeAsset: o.FeeCcy, CreatedAt: millisToRFC3339(o.CTime),
	}
	if fee := decimal(o.Fee); fee != nil && fee.Sign() != 0 {
		v.Fee = portfolio.FormatDecimal(new(big.Rat).Neg(fee), 16)
	}
	v.TakeProfit, v.TakeProfitPrice = positiveText(o.TpTriggerPx), orderPrice(o.TpOrdPx)
	v.StopLoss, v.StopLossPrice = positiveText(o.SlTriggerPx), orderPrice(o.SlOrdPx)
	for _, a := range o.AttachAlgoOrds {
		if v.TakeProfit == "" {
			v.TakeProfit, v.TakeProfitPrice = positiveText(a.TpTriggerPx), orderPrice(a.TpOrdPx)
		}
		if v.StopLoss == "" {
			v.StopLoss, v.StopLossPrice = positiveText(a.SlTriggerPx), orderPrice(a.SlOrdPx)
		}
	}
	size, filled := decimal(o.Sz), decimal(o.AccFillSz)
	if size != nil && size.Sign() > 0 {
		if filled == nil {
			filled = new(big.Rat)
		}
		v.FilledPct = pct(filled, size)
		v.remaining = new(big.Rat).Sub(size, filled)
	}
	v.reference = decimal(o.Px)
	return v
}

func algoOrderView(o okx.AlgoOrder) OrderView {
	v := OrderView{
		Kind: "algo", Instrument: o.InstID, InstrumentType: o.InstType, OrderID: o.AlgoID, ClientOrderID: o.AlgoClOrdID,
		Side: o.Side, PositionSide: o.PosSide, Type: o.OrdType, State: o.State, TradeMode: o.TdMode,
		Price: positiveText(o.OrdPx), Size: positiveText(o.Sz), SizeUnit: sizeUnit(o.InstType, o.TgtCcy),
		TriggerPrice: positiveText(o.TriggerPx), TriggerPriceType: o.TriggerPxType, TakeProfit: positiveText(o.TpTriggerPx), TakeProfitPrice: orderPrice(o.TpOrdPx),
		StopLoss: positiveText(o.SlTriggerPx), StopLossPrice: orderPrice(o.SlOrdPx),
		CallbackRatio: positiveText(o.CallbackRatio), CallbackSpread: positiveText(o.CallbackSpread), ActivePrice: positiveText(o.ActivePx),
		ReduceOnly: isTrue(o.ReduceOnly), ClosePosition: string(o.CloseFraction) == "1", CreatedAt: millisToRFC3339(o.CTime),
	}
	if o.OrdType == "trigger" {
		v.Price = orderPrice(o.OrdPx)
		if o.InstType == okx.InstSpot && o.Side == "buy" && o.OrdPx == "-1" && o.TgtCcy == "" {
			v.SizeUnit = unitQuote
		}
	}
	v.remaining = decimal(o.Sz)
	v.reference = firstPositive(decimal(o.TriggerPx), decimal(o.MoveTriggerPx), decimal(o.SlTriggerPx), decimal(o.TpTriggerPx))
	return v
}

// loadOpenOrders reads open regular orders, then algo orders of each type.
// Algo orders that cannot be read become warnings.
func (s *service) loadOpenOrders(ctx context.Context) ([]OrderView, []string, error) {
	var views, algo []OrderView
	warnings := []string{}
	after := ""
	for page := 0; ; page++ {
		orders, err := s.ex.PendingOrders(ctx, after)
		if err != nil {
			return nil, nil, fmt.Errorf("open orders: %w", err)
		}
		for _, o := range orders {
			views = append(views, regularOrderView(o))
		}
		if len(orders) < okx.PageSize {
			break
		}
		if page+1 >= maxOrderPages {
			warnings = append(warnings, fmt.Sprintf("more than %d open orders: only the newest %d are listed", maxOrderPages*okx.PageSize, maxOrderPages*okx.PageSize))
			break
		}
		after = orders[len(orders)-1].OrdID
	}
	for _, ordType := range okx.AlgoOrderTypes {
		after := ""
		for page := 0; ; page++ {
			orders, err := s.ex.PendingAlgoOrders(ctx, ordType, after)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s algo orders could not be read: %v", ordType, err))
				break
			}
			for _, o := range orders {
				algo = append(algo, algoOrderView(o))
			}
			if len(orders) < okx.PageSize {
				break
			}
			if page+1 >= maxAlgoPages {
				warnings = append(warnings, fmt.Sprintf("more than %d %s algo orders: only the newest are listed", maxAlgoPages*okx.PageSize, ordType))
				break
			}
			after = orders[len(orders)-1].AlgoID
		}
	}
	views = append(views, algo...)
	sort.SliceStable(views, func(i, j int) bool {
		if views[i].Instrument != views[j].Instrument {
			return views[i].Instrument < views[j].Instrument
		}
		return views[i].CreatedAt > views[j].CreatedAt
	})
	return views, warnings, nil
}

// addMarketContext values each order and measures its distance from the
// market, reading instruments and prices only for the types present. It
// returns the total remaining value of the valued regular orders.
func (s *service) addMarketContext(ctx context.Context, views []OrderView, warnings *[]string) (*big.Rat, error) {
	m, err := s.market(ctx)
	if err != nil {
		return nil, err
	}
	instruments := map[string]map[string]okx.Instrument{okx.InstSpot: m.spot}
	prices := map[string]map[string]*big.Rat{okx.InstSpot: m.prices}
	for _, v := range views {
		t := v.InstrumentType
		if _, ok := instruments[t]; ok || t == okx.InstOption {
			continue
		}
		if t == okx.InstMargin {
			// Margin trades the Spot instruments, at Spot prices.
			instruments[t], prices[t] = m.spot, m.prices
			continue
		}
		if byID, err := s.instrumentsOf(ctx, t); err == nil {
			instruments[t] = byID
		} else {
			*warnings = append(*warnings, err.Error())
			instruments[t] = nil
		}
		if byID, err := s.pricesOf(ctx, t); err == nil {
			prices[t] = byID
		} else {
			*warnings = append(*warnings, err.Error())
		}
	}
	total := new(big.Rat)
	for i := range views {
		v := &views[i]
		market := prices[v.InstrumentType][v.Instrument]
		if market != nil {
			v.MarketPrice = rate(market)
			if v.reference != nil && v.reference.Sign() > 0 {
				v.DistancePct = pctChange(v.reference, market)
			}
			if tp := decimal(okx.Text(v.TakeProfit)); tp != nil {
				v.TakeProfitPct = pctChange(tp, market)
			}
			if sl := decimal(okx.Text(v.StopLoss)); sl != nil {
				v.StopLossPct = pctChange(sl, market)
			}
		}
		inst, ok := instruments[v.InstrumentType][v.Instrument]
		if !ok {
			if v.InstrumentType == okx.InstMargin {
				inst = okx.Instrument{InstType: okx.InstMargin, InstID: v.Instrument}
				inst.BaseCcy, inst.QuoteCcy = baseQuote(v.Instrument)
			} else {
				continue
			}
		}
		inst.InstType = v.InstrumentType
		price := firstPositive(v.reference, market)
		if value := notionalUSDT(m.graph, inst, v.remaining, price, v.SizeUnit); value != nil {
			v.ValueUSDT = amount(value)
			if v.Kind == "order" {
				total.Add(total, value)
			}
		}
	}
	return total, nil
}

func registerOrderTools(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_open_orders",
		Description: "Get the user's open OKX orders across Spot, margin and derivatives: regular orders (side, type, price, size, " +
			"how much is filled, attached TP/SL) and algo orders (TP/SL, trigger and trailing stops), with the estimated USDT value " +
			"still unfilled, the market price and the distance of each limit, trigger, take-profit and stop-loss price from it. " +
			"order_id is what amend_order, cancel_order and cancel_algo_order take.",
		Annotations: annotations("OKX open orders"),
	}, s.getOpenOrders)
}

func (s *service) getOpenOrders(ctx context.Context, _ *mcp.CallToolRequest, _ noInput) (*mcp.CallToolResult, OpenOrders, error) {
	var zero OpenOrders
	if _, err := s.requireKey(ctx); err != nil {
		return nil, zero, err
	}
	views, warnings, err := s.loadOpenOrders(ctx)
	if err != nil {
		return nil, zero, err
	}
	total, err := s.addMarketContext(ctx, views, &warnings)
	if err != nil {
		return nil, zero, err
	}
	out := OpenOrders{GeneratedAt: s.opts.Now().UTC(), PriceSource: "OKX last-traded prices", Count: len(views),
		TotalRemainingUSDT: portfolio.FormatDecimal(total, 8), Orders: views, Warnings: warnings}
	if out.Orders == nil {
		out.Orders = []OrderView{}
	}
	if s.opts.HideAmounts {
		out.HideAmounts()
	}
	return nil, out, nil
}
