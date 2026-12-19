package okx

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// FundingRate is the public instrument rate. Funding balances use a separate,
// authenticated account endpoint.
type FundingRate struct {
	InstType        string `json:"instType"`
	InstID          string `json:"instId"`
	Ts              Text   `json:"ts"`
	Rate            Text   `json:"fundingRate"`
	FundingTime     Text   `json:"fundingTime"`
	NextFundingTime Text   `json:"nextFundingTime"`
	RealizedRate    Text   `json:"realizedRate"`
}

func (c *Client) FundingRate(ctx context.Context, id string) (FundingRate, error) {
	var rows []FundingRate
	if err := c.call(ctx, http.MethodGet, "/api/v5/public/funding-rate", url.Values{"instId": {id}}, nil, &rows); err != nil {
		return FundingRate{}, err
	}
	if len(rows) != 1 || rows[0].InstID != id || rows[0].InstType != InstSwap {
		return FundingRate{}, fmt.Errorf("expected one funding forecast for %s", id)
	}
	return rows[0], nil
}

func (c *Client) FundingRateHistory(ctx context.Context, id string, limit int) ([]FundingRate, error) {
	var rows []FundingRate
	q := url.Values{"instId": {id}, "limit": {strconv.Itoa(limit)}}
	if err := c.call(ctx, http.MethodGet, "/api/v5/public/funding-rate-history", q, nil, &rows); err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.InstID != id || r.InstType != InstSwap {
			return nil, fmt.Errorf("unexpected instrument in funding history for %s", id)
		}
	}
	return rows, nil
}
