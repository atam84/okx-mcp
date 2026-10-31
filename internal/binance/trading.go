package binance

import (
	"context"
	"encoding/json"
	"errors"
)

// Text decodes a JSON string, number or boolean into its text form. Binance
// sends most decimals as strings but some fields as numbers, and not every
// Futures response shape is documented with a sample, so the order and
// position types use Text to avoid failing a whole response over one field.
type Text string

func (t *Text) UnmarshalJSON(b []byte) error {
	switch {
	case string(b) == "null":
		*t = ""
	case len(b) > 0 && b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = Text(s)
	case string(b) == "true" || string(b) == "false":
		*t = Text(b)
	default:
		var n json.Number
		if err := json.Unmarshal(b, &n); err != nil {
			return errors.New("expected a string, number or boolean")
		}
		*t = Text(n)
	}
	return nil
}

// SpotOrder is one open Spot order from GET /api/v3/openOrders. The client
// order ID and self-trade-prevention details are not decoded.
type SpotOrder struct {
	Symbol              string `json:"symbol"`
	OrderID             Text   `json:"orderId"`
	OrderListID         Text   `json:"orderListId"`
	Price               Text   `json:"price"`
	OrigQty             Text   `json:"origQty"`
	ExecutedQty         Text   `json:"executedQty"`
	OrigQuoteOrderQty   Text   `json:"origQuoteOrderQty"`
	CummulativeQuoteQty Text   `json:"cummulativeQuoteQty"`
	Status              string `json:"status"`
	TimeInForce         string `json:"timeInForce"`
	Type                string `json:"type"`
	Side                string `json:"side"`
	StopPrice           Text   `json:"stopPrice"`
	TrailingDelta       Text   `json:"trailingDelta"`
	Time                Text   `json:"time"`
	UpdateTime          Text   `json:"updateTime"`
	IsWorking           Text   `json:"isWorking"`
}

// SpotOpenOrders lists every open Spot order across all pairs (request weight 80).
func (c *Client) SpotOpenOrders(ctx context.Context) ([]SpotOrder, error) {
	var response []SpotOrder
	err := c.call(ctx, "/api/v3/openOrders", nil, &response)
	return response, err
}

// FuturesAsset is one margin asset in the USDⓈ-M Futures wallet.
type FuturesAsset struct {
	Asset            string `json:"asset"`
	WalletBalance    Text   `json:"walletBalance"`
	UnrealizedProfit Text   `json:"unrealizedProfit"`
	MarginBalance    Text   `json:"marginBalance"`
	AvailableBalance Text   `json:"availableBalance"`
}

// FuturesAccount is the USDⓈ-M Futures account summary from GET /fapi/v3/account.
// Binance reports the totals in USDT in single-asset mode and in USD in
// multi-asset mode.
type FuturesAccount struct {
	TotalWalletBalance          Text           `json:"totalWalletBalance"`
	TotalUnrealizedProfit       Text           `json:"totalUnrealizedProfit"`
	TotalMarginBalance          Text           `json:"totalMarginBalance"`
	TotalInitialMargin          Text           `json:"totalInitialMargin"`
	TotalMaintMargin            Text           `json:"totalMaintMargin"`
	TotalPositionInitialMargin  Text           `json:"totalPositionInitialMargin"`
	TotalOpenOrderInitialMargin Text           `json:"totalOpenOrderInitialMargin"`
	AvailableBalance            Text           `json:"availableBalance"`
	Assets                      []FuturesAsset `json:"assets"`
}

// FuturesAccountInfo returns the USDⓈ-M Futures account summary (request weight 5).
func (c *Client) FuturesAccountInfo(ctx context.Context) (FuturesAccount, error) {
	var response FuturesAccount
	err := c.call(ctx, "/fapi/v3/account", nil, &response)
	return response, err
}

// FuturesPosition is one USDⓈ-M position from GET /fapi/v3/positionRisk.
// PositionAmt is negative for shorts in one-way mode.
type FuturesPosition struct {
	Symbol                 string `json:"symbol"`
	PositionSide           string `json:"positionSide"`
	PositionAmt            Text   `json:"positionAmt"`
	EntryPrice             Text   `json:"entryPrice"`
	BreakEvenPrice         Text   `json:"breakEvenPrice"`
	MarkPrice              Text   `json:"markPrice"`
	UnrealizedProfit       Text   `json:"unRealizedProfit"`
	LiquidationPrice       Text   `json:"liquidationPrice"`
	IsolatedMargin         Text   `json:"isolatedMargin"`
	Notional               Text   `json:"notional"`
	MarginAsset            string `json:"marginAsset"`
	IsolatedWallet         Text   `json:"isolatedWallet"`
	InitialMargin          Text   `json:"initialMargin"`
	MaintMargin            Text   `json:"maintMargin"`
	PositionInitialMargin  Text   `json:"positionInitialMargin"`
	OpenOrderInitialMargin Text   `json:"openOrderInitialMargin"`
	ADL                    Text   `json:"adl"`
	UpdateTime             Text   `json:"updateTime"`
}

// FuturesPositions returns the USDⓈ-M symbols with a position or open orders
// (request weight 5).
func (c *Client) FuturesPositions(ctx context.Context) ([]FuturesPosition, error) {
	var response []FuturesPosition
	err := c.call(ctx, "/fapi/v3/positionRisk", nil, &response)
	return response, err
}

// FuturesOrder is one open USDⓈ-M order from GET /fapi/v1/openOrders.
type FuturesOrder struct {
	Symbol        string `json:"symbol"`
	OrderID       Text   `json:"orderId"`
	Side          string `json:"side"`
	PositionSide  string `json:"positionSide"`
	Type          string `json:"type"`
	OrigType      string `json:"origType"`
	Status        string `json:"status"`
	TimeInForce   string `json:"timeInForce"`
	Price         Text   `json:"price"`
	StopPrice     Text   `json:"stopPrice"`
	ActivatePrice Text   `json:"activatePrice"`
	PriceRate     Text   `json:"priceRate"`
	OrigQty       Text   `json:"origQty"`
	ExecutedQty   Text   `json:"executedQty"`
	ReduceOnly    Text   `json:"reduceOnly"`
	ClosePosition Text   `json:"closePosition"`
	WorkingType   string `json:"workingType"`
	Time          Text   `json:"time"`
}

// FuturesOpenOrders lists every open USDⓈ-M order across all symbols
// (request weight 40). Since 2025-12-09 stop-loss, take-profit and trailing
// orders live in the Algo service instead; see FuturesOpenAlgoOrders.
func (c *Client) FuturesOpenOrders(ctx context.Context) ([]FuturesOrder, error) {
	var response []FuturesOrder
	err := c.call(ctx, "/fapi/v1/openOrders", nil, &response)
	return response, err
}

// FuturesAlgoOrder is one open USDⓈ-M conditional order (stop-loss,
// take-profit or trailing stop) from GET /fapi/v1/openAlgoOrders.
type FuturesAlgoOrder struct {
	Symbol        string `json:"symbol"`
	AlgoID        Text   `json:"algoId"`
	AlgoType      string `json:"algoType"`
	OrderType     string `json:"orderType"`
	AlgoStatus    string `json:"algoStatus"`
	Side          string `json:"side"`
	PositionSide  string `json:"positionSide"`
	TimeInForce   string `json:"timeInForce"`
	Quantity      Text   `json:"quantity"`
	TriggerPrice  Text   `json:"triggerPrice"`
	Price         Text   `json:"price"`
	ActivatePrice Text   `json:"activatePrice"`
	CallbackRate  Text   `json:"callbackRate"`
	ReduceOnly    Text   `json:"reduceOnly"`
	ClosePosition Text   `json:"closePosition"`
	WorkingType   string `json:"workingType"`
	CreateTime    Text   `json:"createTime"`
}

// FuturesOpenAlgoOrders lists every open USDⓈ-M conditional order across all
// symbols (request weight 40).
func (c *Client) FuturesOpenAlgoOrders(ctx context.Context) ([]FuturesAlgoOrder, error) {
	var response []FuturesAlgoOrder
	err := c.call(ctx, "/fapi/v1/openAlgoOrders", nil, &response)
	return response, err
}
