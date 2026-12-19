package okx

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

// Candle keeps decimal strings unchanged. For Spot, volume is in the base
// currency and volCcyQuote is the turnover in the quote currency.
type Candle struct {
	OpenMS      int64  `json:"open_ms"`
	Open        string `json:"open"`
	High        string `json:"high"`
	Low         string `json:"low"`
	Close       string `json:"close"`
	Volume      string `json:"volume"`
	QuoteVolume string `json:"quote_volume"`
	Confirmed   bool   `json:"confirmed"`
}

// HistoryCandles fetches one page. OKX uses "after" to request older bars.
func (c *Client) HistoryCandles(ctx context.Context, instID, bar string, after int64, limit int) ([]Candle, error) {
	q := url.Values{"instId": {instID}, "bar": {bar}, "after": {strconv.FormatInt(after, 10)}, "limit": {strconv.Itoa(limit)}}
	var rows [][]Text
	if err := c.call(ctx, http.MethodGet, "/api/v5/market/history-candles", q, nil, &rows); err != nil {
		return nil, err
	}
	out := make([]Candle, 0, len(rows))
	for _, r := range rows {
		if len(r) != 9 || (r[8] != "0" && r[8] != "1") {
			return nil, fmt.Errorf("malformed OKX candle or missing confirmation flag")
		}
		ts, err := strconv.ParseInt(string(r[0]), 10, 64)
		if err != nil || ts <= 0 {
			return nil, fmt.Errorf("invalid OKX candle timestamp")
		}
		out = append(out, Candle{OpenMS: ts, Open: string(r[1]), High: string(r[2]), Low: string(r[3]), Close: string(r[4]), Volume: string(r[5]), QuoteVolume: string(r[7]), Confirmed: r[8] == "1"})
	}
	return out, nil
}
