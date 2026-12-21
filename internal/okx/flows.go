package okx

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// Deposit is one deposit record. Only the currency, amount, time, state and
// record ID are decoded: addresses, chains and transaction hashes are never
// read into memory.
type Deposit struct {
	Ccy   string `json:"ccy"`
	Amt   Text   `json:"amt"`
	Ts    Text   `json:"ts"`
	State string `json:"state"`
	DepID string `json:"depId"`
}

// Withdrawal is one withdrawal record, decoded as narrowly as a deposit,
// plus its fee, which leaves the account too.
type Withdrawal struct {
	Ccy    string `json:"ccy"`
	Amt    Text   `json:"amt"`
	Fee    Text   `json:"fee"`
	FeeCcy string `json:"feeCcy"`
	Ts     Text   `json:"ts"`
	State  string `json:"state"`
	WdID   string `json:"wdId"`
}

func historyQuery(before int64) url.Values {
	q := url.Values{"limit": {strconv.Itoa(PageSize)}}
	if before > 0 {
		q.Set("after", strconv.FormatInt(before, 10))
	}
	return q
}

// DepositHistory returns one page of deposits, newest first. Pass the
// oldest ts of a page as before for the next one; 0 starts from the newest.
func (c *Client) DepositHistory(ctx context.Context, before int64) ([]Deposit, error) {
	var out []Deposit
	err := c.call(ctx, http.MethodGet, "/api/v5/asset/deposit-history", historyQuery(before), nil, &out)
	return out, err
}

// WithdrawalHistory returns one page of withdrawals, newest first, paged
// like DepositHistory.
func (c *Client) WithdrawalHistory(ctx context.Context, before int64) ([]Withdrawal, error) {
	var out []Withdrawal
	err := c.call(ctx, http.MethodGet, "/api/v5/asset/withdrawal-history", historyQuery(before), nil, &out)
	return out, err
}
