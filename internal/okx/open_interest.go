package okx

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

type OpenInterest struct {
	InstType  string `json:"instType"`
	InstID    string `json:"instId"`
	Ts        Text   `json:"ts"`
	Contracts Text   `json:"oi"`
	Coin      Text   `json:"oiCcy"`
	USD       Text   `json:"oiUsd"`
}

func (c *Client) OpenInterest(ctx context.Context, kind, id string) (OpenInterest, error) {
	var rows []OpenInterest
	q := url.Values{"instType": {kind}, "instId": {id}}
	if err := c.call(ctx, http.MethodGet, "/api/v5/public/open-interest", q, nil, &rows); err != nil {
		return OpenInterest{}, err
	}
	if len(rows) != 1 || rows[0].InstID != id || rows[0].InstType != kind {
		return OpenInterest{}, fmt.Errorf("expected one open interest observation for %s", id)
	}
	return rows[0], nil
}

func (c *Client) OpenInterestHistory(ctx context.Context, id, period string, limit int) ([]OpenInterest, error) {
	var rows [][]Text
	q := url.Values{"instId": {id}, "period": {period}, "limit": {strconv.Itoa(limit)}}
	if err := c.call(ctx, http.MethodGet, "/api/v5/rubik/stat/contracts/open-interest-history", q, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]OpenInterest, 0, len(rows))
	for _, r := range rows {
		if len(r) != 4 {
			return nil, fmt.Errorf("malformed OKX open interest history")
		}
		out = append(out, OpenInterest{InstID: id, Ts: r[0], Contracts: r[1], Coin: r[2], USD: r[3]})
	}
	return out, nil
}
