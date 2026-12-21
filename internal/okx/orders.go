package okx

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// PageSize is the most records OKX returns per order or fill request.
const PageSize = 100

// AttachedAlgo is a TP/SL attached to a regular order.
type AttachedAlgo struct {
	AttachAlgoID      string `json:"attachAlgoId"`
	AttachAlgoClOrdID string `json:"attachAlgoClOrdId"`
	TpTriggerPx       Text   `json:"tpTriggerPx"`
	TpTriggerPxType   string `json:"tpTriggerPxType"`
	TpOrdPx           Text   `json:"tpOrdPx"`
	SlTriggerPx       Text   `json:"slTriggerPx"`
	SlTriggerPxType   string `json:"slTriggerPxType"`
	SlOrdPx           Text   `json:"slOrdPx"`
}

// Order is one regular order, open or from GET /api/v5/trade/order.
type Order struct {
	InstType string `json:"instType"`
	InstID   string `json:"instId"`
	OrdID    string `json:"ordId"`
	ClOrdID  string `json:"clOrdId"`
	Side     string `json:"side"`
	PosSide  string `json:"posSide"`
	OrdType  string `json:"ordType"`
	// State is live, partially_filled, filled, canceled or mmp_canceled.
	State  string `json:"state"`
	TdMode string `json:"tdMode"`
	// TgtCcy is the unit of Sz for Spot market orders: base_ccy or quote_ccy.
	TgtCcy string `json:"tgtCcy"`
	Ccy    string `json:"ccy"`
	Px     Text   `json:"px"`
	// Sz is in the base currency for Spot (or per TgtCcy for market orders),
	// in contracts for derivatives.
	Sz             Text           `json:"sz"`
	AccFillSz      Text           `json:"accFillSz"`
	AvgPx          Text           `json:"avgPx"`
	FillPx         Text           `json:"fillPx"`
	Fee            Text           `json:"fee"`
	FeeCcy         string         `json:"feeCcy"`
	Pnl            Text           `json:"pnl"`
	ReduceOnly     Text           `json:"reduceOnly"`
	TpTriggerPx    Text           `json:"tpTriggerPx"`
	TpOrdPx        Text           `json:"tpOrdPx"`
	SlTriggerPx    Text           `json:"slTriggerPx"`
	SlOrdPx        Text           `json:"slOrdPx"`
	AttachAlgoOrds []AttachedAlgo `json:"attachAlgoOrds"`
	CTime          Text           `json:"cTime"`
	UTime          Text           `json:"uTime"`
	Tag            string         `json:"tag"`
	// AlgoID and AlgoClOrdID name the algo order that created this order
	// when it triggered (order history).
	AlgoID      string `json:"algoId"`
	AlgoClOrdID string `json:"algoClOrdId"`
}

// PendingOrders returns one page of open orders of every instrument type,
// newest first. Pass the last ordID of a page as after for the next one.
func (c *Client) PendingOrders(ctx context.Context, after string) ([]Order, error) {
	q := url.Values{"limit": {strconv.Itoa(PageSize)}}
	if after != "" {
		q.Set("after", after)
	}
	var response []Order
	err := c.call(ctx, http.MethodGet, "/api/v5/trade/orders-pending", q, nil, &response)
	return response, err
}

// OrderDetails returns one order by its OKX ID or, if ordID is empty, the
// latest order with this client order ID.
func (c *Client) OrderDetails(ctx context.Context, instID, ordID, clOrdID string) (Order, error) {
	q := url.Values{"instId": {instID}}
	if ordID != "" {
		q.Set("ordId", ordID)
	} else {
		q.Set("clOrdId", clOrdID)
	}
	var response []Order
	if err := c.call(ctx, http.MethodGet, "/api/v5/trade/order", q, nil, &response); err != nil {
		return Order{}, err
	}
	return first(response, "order")
}

// AlgoOrder is one open algo order: TP/SL (conditional, oco), trigger or
// trailing stop (move_order_stop).
type AlgoOrder struct {
	InstType    string `json:"instType"`
	InstID      string `json:"instId"`
	AlgoID      string `json:"algoId"`
	AlgoClOrdID string `json:"algoClOrdId"`
	OrdType     string `json:"ordType"`
	Side        string `json:"side"`
	PosSide     string `json:"posSide"`
	TdMode      string `json:"tdMode"`
	TgtCcy      string `json:"tgtCcy"`
	State       string `json:"state"`
	Sz          Text   `json:"sz"`
	// CloseFraction is "1" when the order closes the whole position.
	CloseFraction   Text   `json:"closeFraction"`
	TpTriggerPx     Text   `json:"tpTriggerPx"`
	TpTriggerPxType string `json:"tpTriggerPxType"`
	TpOrdPx         Text   `json:"tpOrdPx"`
	SlTriggerPx     Text   `json:"slTriggerPx"`
	SlTriggerPxType string `json:"slTriggerPxType"`
	SlOrdPx         Text   `json:"slOrdPx"`
	TriggerPx       Text   `json:"triggerPx"`
	TriggerPxType   string `json:"triggerPxType"`
	OrdPx           Text   `json:"ordPx"`
	CallbackRatio   Text   `json:"callbackRatio"`
	CallbackSpread  Text   `json:"callbackSpread"`
	ActivePx        Text   `json:"activePx"`
	MoveTriggerPx   Text   `json:"moveTriggerPx"`
	ReduceOnly      Text   `json:"reduceOnly"`
	CTime           Text   `json:"cTime"`
	Tag             string `json:"tag"`
}

// AlgoOrderTypes are the ordType groups read as open algo orders. OKX takes
// conditional and oco in one request; every other type needs its own.
var AlgoOrderTypes = []string{"conditional,oco", "trigger", "move_order_stop"}

// PendingAlgoOrders returns one page of open algo orders of the given types.
func (c *Client) PendingAlgoOrders(ctx context.Context, ordType, after string) ([]AlgoOrder, error) {
	q := url.Values{"ordType": {ordType}, "limit": {strconv.Itoa(PageSize)}}
	if after != "" {
		q.Set("after", after)
	}
	var response []AlgoOrder
	err := c.call(ctx, http.MethodGet, "/api/v5/trade/orders-algo-pending", q, nil, &response)
	return response, err
}

// FillQuery selects filled trades from the last 3 months. InstType is
// required by OKX; InstID narrows to one instrument. After pages backwards
// by bill ID.
type FillQuery struct {
	InstType string
	InstID   string
	Begin    time.Time
	End      time.Time
	After    string
}

// Fill is one filled trade.
type Fill struct {
	FillTime Text   `json:"fillTime,omitempty"`
	InstType string `json:"instType"`
	InstID   string `json:"instId"`
	TradeID  string `json:"tradeId"`
	OrdID    string `json:"ordId"`
	ClOrdID  string `json:"clOrdId"`
	BillID   string `json:"billId"`
	Side     string `json:"side"`
	PosSide  string `json:"posSide"`
	// ExecType is T (taker) or M (maker).
	ExecType string `json:"execType"`
	FillPx   Text   `json:"fillPx"`
	// FillSz is in the base currency for Spot, in contracts for derivatives.
	FillSz  Text `json:"fillSz"`
	FillPnl Text `json:"fillPnl"`
	// Fee is negative when charged and positive for a rebate.
	Fee    Text   `json:"fee"`
	FeeCcy string `json:"feeCcy"`
	Ts     Text   `json:"ts"`
	Tag    string `json:"tag"`
}

// Fills returns one page of filled trades, newest first (GET
// /api/v5/trade/fills-history, which covers the last 3 months).
func (c *Client) Fills(ctx context.Context, q FillQuery) ([]Fill, error) {
	v := url.Values{"instType": {q.InstType}, "limit": {strconv.Itoa(PageSize)}}
	if q.InstID != "" {
		v.Set("instId", q.InstID)
	}
	if !q.Begin.IsZero() {
		v.Set("begin", strconv.FormatInt(q.Begin.UnixMilli(), 10))
	}
	if !q.End.IsZero() {
		v.Set("end", strconv.FormatInt(q.End.UnixMilli(), 10))
	}
	if q.After != "" {
		v.Set("after", q.After)
	}
	var response []Fill
	err := c.call(ctx, http.MethodGet, "/api/v5/trade/fills-history", v, nil, &response)
	return response, err
}

// OrderHistoryQuery selects completed orders (filled or canceled) of one
// instrument type placed or completed in the last 3 months. Begin filters on
// the creation time; After pages backwards by order ID.
type OrderHistoryQuery struct {
	InstType string
	Begin    time.Time
	After    string
}

// OrderHistory returns one page of completed orders, newest first (GET
// /api/v5/trade/orders-history-archive).
func (c *Client) OrderHistory(ctx context.Context, q OrderHistoryQuery) ([]Order, error) {
	v := url.Values{"instType": {q.InstType}, "limit": {strconv.Itoa(PageSize)}}
	if !q.Begin.IsZero() {
		v.Set("begin", strconv.FormatInt(q.Begin.UnixMilli(), 10))
	}
	if q.After != "" {
		v.Set("after", q.After)
	}
	var response []Order
	err := c.call(ctx, http.MethodGet, "/api/v5/trade/orders-history-archive", v, nil, &response)
	return response, err
}
