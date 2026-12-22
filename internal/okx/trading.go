package okx

import (
	"context"
	"net/http"
)

// The requests below change the account. The client refuses them unless it
// was built with Options.Trading.

// AttachAlgoRequest is a TP/SL attached to a new order. It becomes active
// when the order fills; an order price of "-1" executes at market.
type AttachAlgoRequest struct {
	AttachAlgoClOrdID string `json:"attachAlgoClOrdId,omitempty"`
	TpTriggerPx       string `json:"tpTriggerPx,omitempty"`
	TpOrdPx           string `json:"tpOrdPx,omitempty"`
	TpTriggerPxType   string `json:"tpTriggerPxType,omitempty"`
	SlTriggerPx       string `json:"slTriggerPx,omitempty"`
	SlOrdPx           string `json:"slOrdPx,omitempty"`
	SlTriggerPxType   string `json:"slTriggerPxType,omitempty"`
}

// OrderRequest is POST /api/v5/trade/order.
type OrderRequest struct {
	InstID string `json:"instId"`
	// TdMode is cash (Spot without margin), cross or isolated.
	TdMode  string `json:"tdMode"`
	ClOrdID string `json:"clOrdId,omitempty"`
	Side    string `json:"side"`
	PosSide string `json:"posSide,omitempty"`
	OrdType string `json:"ordType"`
	Sz      string `json:"sz"`
	Px      string `json:"px,omitempty"`
	// ReduceOnly applies to derivatives in net mode.
	ReduceOnly bool `json:"reduceOnly,omitempty"`
	// TgtCcy is the unit of Sz for Spot market orders: base_ccy or quote_ccy.
	TgtCcy string `json:"tgtCcy,omitempty"`
	// BanAmend rejects a Spot market order the balance cannot cover in full,
	// instead of OKX shrinking it.
	BanAmend       bool                `json:"banAmend,omitempty"`
	AttachAlgoOrds []AttachAlgoRequest `json:"attachAlgoOrds,omitempty"`
	// Tag is OKX's order tag: letters and digits, at most 16.
	Tag string `json:"tag,omitempty"`
}

// OrderAck is OKX's answer to a place, amend or cancel request.
type OrderAck struct {
	OrdID   string `json:"ordId"`
	ClOrdID string `json:"clOrdId"`
	SCode   Text   `json:"sCode"`
	SMsg    string `json:"sMsg"`
	Ts      Text   `json:"ts"`
}

func ack[T any](path string, items []T, scode func(T) (Text, string)) (T, error) {
	item, err := first(items, "acknowledgement")
	if err != nil {
		return item, &TransportError{Path: path, Reason: "OKX returned no acknowledgement; the request may or may not have been executed"}
	}
	if code, msg := scode(item); code != "" && code != "0" {
		return item, &APIError{Path: path, Status: http.StatusOK, Code: "1", SCode: string(code), Message: cleanMessage(string(code), msg)}
	}
	return item, nil
}

func orderAck(path string, items []OrderAck) (OrderAck, error) {
	return ack(path, items, func(a OrderAck) (Text, string) { return a.SCode, a.SMsg })
}

// PlaceOrder places one order.
func (c *Client) PlaceOrder(ctx context.Context, r OrderRequest) (OrderAck, error) {
	const path = "/api/v5/trade/order"
	var response []OrderAck
	if err := c.call(ctx, http.MethodPost, path, nil, r, &response); err != nil {
		return OrderAck{}, err
	}
	return orderAck(path, response)
}

// AmendRequest is POST /api/v5/trade/amend-order. NewSz is the new total
// size, including what has already filled.
type AmendRequest struct {
	InstID    string `json:"instId"`
	OrdID     string `json:"ordId,omitempty"`
	ClOrdID   string `json:"clOrdId,omitempty"`
	ReqID     string `json:"reqId,omitempty"`
	NewSz     string `json:"newSz,omitempty"`
	NewPx     string `json:"newPx,omitempty"`
	CxlOnFail bool   `json:"cxlOnFail,omitempty"`
}

// AmendOrder changes the size or price of an open order.
func (c *Client) AmendOrder(ctx context.Context, r AmendRequest) (OrderAck, error) {
	const path = "/api/v5/trade/amend-order"
	var response []OrderAck
	if err := c.call(ctx, http.MethodPost, path, nil, r, &response); err != nil {
		return OrderAck{}, err
	}
	return orderAck(path, response)
}

// CancelRequest is POST /api/v5/trade/cancel-order.
type CancelRequest struct {
	InstID  string `json:"instId"`
	OrdID   string `json:"ordId,omitempty"`
	ClOrdID string `json:"clOrdId,omitempty"`
}

// CancelOrder cancels one open order.
func (c *Client) CancelOrder(ctx context.Context, r CancelRequest) (OrderAck, error) {
	const path = "/api/v5/trade/cancel-order"
	var response []OrderAck
	if err := c.call(ctx, http.MethodPost, path, nil, r, &response); err != nil {
		return OrderAck{}, err
	}
	return orderAck(path, response)
}

// AlgoOrderRequest is POST /api/v5/trade/order-algo for a standalone algo order.
type AlgoOrderRequest struct {
	TriggerPx      string `json:"triggerPx,omitempty"`
	TriggerPxType  string `json:"triggerPxType,omitempty"`
	OrderPx        string `json:"orderPx,omitempty"`
	CallbackRatio  string `json:"callbackRatio,omitempty"`
	CallbackSpread string `json:"callbackSpread,omitempty"`
	ActivePx       string `json:"activePx,omitempty"`
	InstID         string `json:"instId"`
	TdMode         string `json:"tdMode"`
	Side           string `json:"side"`
	PosSide        string `json:"posSide,omitempty"`
	OrdType        string `json:"ordType"`
	Sz             string `json:"sz,omitempty"`
	// CloseFraction "1" closes the whole position when triggered (derivatives).
	CloseFraction   string `json:"closeFraction,omitempty"`
	AlgoClOrdID     string `json:"algoClOrdId,omitempty"`
	TgtCcy          string `json:"tgtCcy,omitempty"`
	ReduceOnly      bool   `json:"reduceOnly,omitempty"`
	TpTriggerPx     string `json:"tpTriggerPx,omitempty"`
	TpOrdPx         string `json:"tpOrdPx,omitempty"`
	TpTriggerPxType string `json:"tpTriggerPxType,omitempty"`
	SlTriggerPx     string `json:"slTriggerPx,omitempty"`
	SlOrdPx         string `json:"slOrdPx,omitempty"`
	SlTriggerPxType string `json:"slTriggerPxType,omitempty"`
	Tag             string `json:"tag,omitempty"`
}

// AlgoAck is OKX's answer to an algo order request.
type AlgoAck struct {
	AlgoID      string `json:"algoId"`
	AlgoClOrdID string `json:"algoClOrdId"`
	SCode       Text   `json:"sCode"`
	SMsg        string `json:"sMsg"`
}

func algoAck(path string, items []AlgoAck) (AlgoAck, error) {
	return ack(path, items, func(a AlgoAck) (Text, string) { return a.SCode, a.SMsg })
}

// PlaceAlgoOrder places one standalone algo order.
func (c *Client) PlaceAlgoOrder(ctx context.Context, r AlgoOrderRequest) (AlgoAck, error) {
	const path = "/api/v5/trade/order-algo"
	var response []AlgoAck
	if err := c.call(ctx, http.MethodPost, path, nil, r, &response); err != nil {
		return AlgoAck{}, err
	}
	return algoAck(path, response)
}

// CancelAlgoRequest identifies one algo order.
type CancelAlgoRequest struct {
	InstID string `json:"instId"`
	AlgoID string `json:"algoId"`
}

// CancelAlgoOrder cancels one algo order (TP/SL, trigger or trailing stop).
func (c *Client) CancelAlgoOrder(ctx context.Context, r CancelAlgoRequest) (AlgoAck, error) {
	const path = "/api/v5/trade/cancel-algos"
	var response []AlgoAck
	if err := c.call(ctx, http.MethodPost, path, nil, []CancelAlgoRequest{r}, &response); err != nil {
		return AlgoAck{}, err
	}
	return algoAck(path, response)
}

// ClosePositionRequest is POST /api/v5/trade/close-position: it closes the
// whole position with a market order.
type ClosePositionRequest struct {
	InstID  string `json:"instId"`
	PosSide string `json:"posSide,omitempty"`
	MgnMode string `json:"mgnMode"`
	Ccy     string `json:"ccy,omitempty"`
	// AutoCxl also cancels pending orders that would close this position.
	AutoCxl bool   `json:"autoCxl,omitempty"`
	ClOrdID string `json:"clOrdId,omitempty"`
	Tag     string `json:"tag,omitempty"`
}

// ClosePositionAck is OKX's answer to a close-position request.
type ClosePositionAck struct {
	InstID  string `json:"instId"`
	PosSide string `json:"posSide"`
	ClOrdID string `json:"clOrdId"`
}

// ClosePosition closes one position at market.
func (c *Client) ClosePosition(ctx context.Context, r ClosePositionRequest) (ClosePositionAck, error) {
	const path = "/api/v5/trade/close-position"
	var response []ClosePositionAck
	if err := c.call(ctx, http.MethodPost, path, nil, r, &response); err != nil {
		return ClosePositionAck{}, err
	}
	return ack(path, response, func(ClosePositionAck) (Text, string) { return "", "" })
}
