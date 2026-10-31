package binance

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// TradeQuery selects the user's trades of one symbol: Binance has no
// all-symbols trade history. With zero Start and End it asks for the most
// recent trades; otherwise End - Start must fit Binance's window, 24 hours for
// Spot and 7 days for Futures, both bounds inclusive.
type TradeQuery struct {
	Symbol string
	Start  time.Time
	End    time.Time
	Limit  int
}

func (q TradeQuery) values() url.Values {
	v := url.Values{"symbol": {q.Symbol}}
	if !q.Start.IsZero() {
		v.Set("startTime", strconv.FormatInt(q.Start.UnixMilli(), 10))
	}
	if !q.End.IsZero() {
		v.Set("endTime", strconv.FormatInt(q.End.UnixMilli(), 10))
	}
	if q.Limit > 0 {
		v.Set("limit", strconv.Itoa(q.Limit))
	}
	return v
}

// SpotTrade is one filled Spot trade from GET /api/v3/myTrades.
type SpotTrade struct {
	Symbol          string `json:"symbol"`
	ID              Text   `json:"id"`
	OrderID         Text   `json:"orderId"`
	Price           Text   `json:"price"`
	Qty             Text   `json:"qty"`
	QuoteQty        Text   `json:"quoteQty"`
	Commission      Text   `json:"commission"`
	CommissionAsset string `json:"commissionAsset"`
	Time            Text   `json:"time"`
	IsBuyer         Text   `json:"isBuyer"`
	IsMaker         Text   `json:"isMaker"`
}

// SpotTrades returns the user's filled trades of one Spot pair, at most 1000
// per request (request weight 20).
func (c *Client) SpotTrades(ctx context.Context, q TradeQuery) ([]SpotTrade, error) {
	var response []SpotTrade
	err := c.call(ctx, "/api/v3/myTrades", q.values(), &response)
	return response, err
}

// FuturesTrade is one filled USDⓈ-M trade from GET /fapi/v1/userTrades.
type FuturesTrade struct {
	Symbol          string `json:"symbol"`
	ID              Text   `json:"id"`
	OrderID         Text   `json:"orderId"`
	Side            string `json:"side"`
	PositionSide    string `json:"positionSide"`
	Price           Text   `json:"price"`
	Qty             Text   `json:"qty"`
	QuoteQty        Text   `json:"quoteQty"`
	RealizedPnl     Text   `json:"realizedPnl"`
	MarginAsset     string `json:"marginAsset"`
	Commission      Text   `json:"commission"`
	CommissionAsset string `json:"commissionAsset"`
	Time            Text   `json:"time"`
	Buyer           Text   `json:"buyer"`
	Maker           Text   `json:"maker"`
}

// FuturesTrades returns the user's filled trades of one USDⓈ-M symbol, at
// most 1000 per request (request weight 5). Binance keeps only the past
// 3 months, and returns the last 7 days when no period is given.
func (c *Client) FuturesTrades(ctx context.Context, q TradeQuery) ([]FuturesTrade, error) {
	var response []FuturesTrade
	err := c.call(ctx, "/fapi/v1/userTrades", q.values(), &response)
	return response, err
}
