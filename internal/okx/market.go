package okx

import (
	"context"
	"net/http"
	"net/url"
)

// Instrument is one tradable instrument from GET /api/v5/public/instruments.
type Instrument struct {
	InstType string `json:"instType"`
	InstID   string `json:"instId"`
	// BaseCcy and QuoteCcy are set for SPOT and MARGIN.
	BaseCcy  string `json:"baseCcy"`
	QuoteCcy string `json:"quoteCcy"`
	// SettleCcy is the settlement and margin currency of derivatives.
	SettleCcy string `json:"settleCcy"`
	// CtVal is one contract's face value: in CtValCcy (the base currency) for
	// linear contracts, in USD for inverse ones.
	CtVal    Text   `json:"ctVal"`
	CtValCcy string `json:"ctValCcy"`
	// CtType is "linear" or "inverse" for derivatives.
	CtType   string `json:"ctType"`
	Uly      string `json:"uly"`
	TickSz   Text   `json:"tickSz"`
	LotSz    Text   `json:"lotSz"`
	MinSz    Text   `json:"minSz"`
	MaxLmtSz Text   `json:"maxLmtSz"`
	MaxMktSz Text   `json:"maxMktSz"`
	Lever    Text   `json:"lever"`
	ListTime Text   `json:"listTime"`
	ExpTime  Text   `json:"expTime"`
	// State is "live" for normal trading; also suspend, preopen, test,
	// rebase or post_only.
	State string `json:"state"`
	// GroupID is the trading fee group, matched with FeeRates.Groups.
	GroupID string `json:"groupId"`
	// InstCategory is the base asset's category: 1 crypto, 3 stocks,
	// 4 commodities, 5 forex, 6 bonds, empty when unknown.
	InstCategory string `json:"instCategory"`
}

// Instruments returns every instrument of one type (SPOT, SWAP, FUTURES, ...).
func (c *Client) Instruments(ctx context.Context, instType string) ([]Instrument, error) {
	var response []Instrument
	err := c.call(ctx, http.MethodGet, "/api/v5/public/instruments", url.Values{"instType": {instType}}, nil, &response)
	return response, err
}

// Ticker is the latest market data of one instrument.
type Ticker struct {
	InstType  string `json:"instType"`
	InstID    string `json:"instId"`
	Last      Text   `json:"last"`
	AskPx     Text   `json:"askPx"`
	AskSz     Text   `json:"askSz"`
	BidPx     Text   `json:"bidPx"`
	BidSz     Text   `json:"bidSz"`
	Open24h   Text   `json:"open24h"`
	High24h   Text   `json:"high24h"`
	Low24h    Text   `json:"low24h"`
	VolCcy24h Text   `json:"volCcy24h"`
	Vol24h    Text   `json:"vol24h"`
	Ts        Text   `json:"ts"`
}

// Tickers returns the ticker of every instrument of one type.
func (c *Client) Tickers(ctx context.Context, instType string) ([]Ticker, error) {
	var response []Ticker
	err := c.call(ctx, http.MethodGet, "/api/v5/market/tickers", url.Values{"instType": {instType}}, nil, &response)
	return response, err
}

// Ticker returns the latest market data of one instrument.
func (c *Client) Ticker(ctx context.Context, instID string) (Ticker, error) {
	var response []Ticker
	if err := c.call(ctx, http.MethodGet, "/api/v5/market/ticker", url.Values{"instId": {instID}}, nil, &response); err != nil {
		return Ticker{}, err
	}
	return first(response, "ticker for "+instID)
}
