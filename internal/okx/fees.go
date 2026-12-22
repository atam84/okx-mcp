package okx

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
)

// FeeGroup is one trading fee group of an instrument type. OKX writes a
// commission as a negative rate and a rebate as a positive one.
type FeeGroup struct {
	GroupID string `json:"groupId"`
	Maker   Text   `json:"maker"`
	Taker   Text   `json:"taker"`
}

// FeeRates is the account's fee level for one instrument type. Maker and
// Taker apply to Spot USDT pairs, the USDC fields to other Spot quotes and
// the U fields to USDT-margined contracts; OKX deprecates the contract
// fields in favor of FeeGroups.
type FeeRates struct {
	InstType  string     `json:"instType"`
	Level     string     `json:"level"`
	Maker     Text       `json:"maker"`
	Taker     Text       `json:"taker"`
	MakerUSDC Text       `json:"makerUSDC"`
	TakerUSDC Text       `json:"takerUSDC"`
	MakerU    Text       `json:"makerU"`
	TakerU    Text       `json:"takerU"`
	Groups    []FeeGroup `json:"feeGroup"`
	Ts        Text       `json:"ts"`
}

var (
	spotFeeID     = regexp.MustCompile(`^[A-Z0-9]{1,20}-[A-Z0-9]{1,20}$`)
	swapFeeFamily = regexp.MustCompile(`^[A-Z0-9]{1,20}-(USDT|USDC)$`)
)

// FeeRates reads the account's Spot or linear swap fee rates. instID narrows
// a Spot query and family (such as BTC-USDT) a swap query; both may be empty.
func (c *Client) FeeRates(ctx context.Context, instType, instID, family string) (FeeRates, error) {
	q := url.Values{"instType": {instType}}
	switch {
	case instType == InstSpot && family == "" && (instID == "" || spotFeeID.MatchString(instID)):
		if instID != "" {
			q.Set("instId", instID)
		}
	case instType == InstSwap && instID == "" && (family == "" || swapFeeFamily.MatchString(family)):
		if family != "" {
			q.Set("instFamily", family)
		}
	default:
		return FeeRates{}, errors.New("fee rates cover Spot pairs and linear swap families only")
	}
	var rows []FeeRates
	if err := c.call(ctx, http.MethodGet, "/api/v5/account/trade-fee", q, nil, &rows); err != nil {
		return FeeRates{}, err
	}
	if len(rows) != 1 || rows[0].InstType != instType {
		return FeeRates{}, errors.New("unexpected OKX fee rate response")
	}
	return rows[0], nil
}
