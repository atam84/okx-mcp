package okx

import (
	"context"
	"net/http"
)

// AccountConfig is GET /api/v5/account/config: the account's modes and the
// permissions of the API key making the request.
type AccountConfig struct {
	UID     string `json:"uid"`
	MainUID string `json:"mainUid"`
	// AcctLv is the account mode: 1 Spot, 2 Futures, 3 Multi-currency margin,
	// 4 Portfolio margin.
	AcctLv string `json:"acctLv"`
	// PosMode is long_short_mode or net_mode.
	PosMode string `json:"posMode"`
	// Perm lists the key's permissions, comma-separated: read_only, trade, withdraw.
	Perm  string `json:"perm"`
	IP    string `json:"ip"`
	Label string `json:"label"`
	// AutoLoan is true when the account borrows automatically (margin modes).
	AutoLoan Text `json:"autoLoan"`
	// EnableSpotBorrow is true when Spot mode may borrow.
	EnableSpotBorrow Text `json:"enableSpotBorrow"`
}

// AccountConfig returns the account's configuration and the key's permissions.
func (c *Client) AccountConfig(ctx context.Context) (AccountConfig, error) {
	var response []AccountConfig
	if err := c.call(ctx, http.MethodGet, "/api/v5/account/config", nil, nil, &response); err != nil {
		return AccountConfig{}, err
	}
	return first(response, "account configuration")
}

// CurrencyBalance is one currency of the trading account.
type CurrencyBalance struct {
	Ccy string `json:"ccy"`
	// Eq is the currency's equity: cash balance plus the unrealized P&L of
	// positions margined in it.
	Eq        Text `json:"eq"`
	CashBal   Text `json:"cashBal"`
	AvailBal  Text `json:"availBal"`
	FrozenBal Text `json:"frozenBal"`
	OrdFrozen Text `json:"ordFrozen"`
	Liab      Text `json:"liab"`
	Upl       Text `json:"upl"`
	IsoEq     Text `json:"isoEq"`
	AvailEq   Text `json:"availEq"`
	EqUsd     Text `json:"eqUsd"`
	Imr       Text `json:"imr"`
	Mmr       Text `json:"mmr"`
	MgnRatio  Text `json:"mgnRatio"`
	Interest  Text `json:"interest"`
	// SpotBal, OpenAvgPx (USD), SpotUpl (USD) and TotalPnl (USD) are OKX's
	// own Spot cost tracking.
	SpotBal   Text `json:"spotBal"`
	OpenAvgPx Text `json:"openAvgPx"`
	SpotUpl   Text `json:"spotUpl"`
	TotalPnl  Text `json:"totalPnl"`
	UTime     Text `json:"uTime"`
}

// AccountBalance is the trading account from GET /api/v5/account/balance.
// The account-level amounts are in USD.
type AccountBalance struct {
	TotalEq     Text              `json:"totalEq"`
	AdjEq       Text              `json:"adjEq"`
	IsoEq       Text              `json:"isoEq"`
	AvailEq     Text              `json:"availEq"`
	OrdFroz     Text              `json:"ordFroz"`
	Imr         Text              `json:"imr"`
	Mmr         Text              `json:"mmr"`
	MgnRatio    Text              `json:"mgnRatio"`
	NotionalUsd Text              `json:"notionalUsd"`
	Upl         Text              `json:"upl"`
	UTime       Text              `json:"uTime"`
	Details     []CurrencyBalance `json:"details"`
}

// Balance returns the trading account (the unified account used for Spot
// and derivatives).
func (c *Client) Balance(ctx context.Context) (AccountBalance, error) {
	var response []AccountBalance
	if err := c.call(ctx, http.MethodGet, "/api/v5/account/balance", nil, nil, &response); err != nil {
		return AccountBalance{}, err
	}
	if len(response) == 0 {
		return AccountBalance{}, nil
	}
	return response[0], nil
}

// Position is one open position from GET /api/v5/account/positions.
type Position struct {
	InstType string `json:"instType"`
	InstID   string `json:"instId"`
	PosID    string `json:"posId"`
	// MgnMode is cross or isolated.
	MgnMode string `json:"mgnMode"`
	// PosSide is long or short in long/short mode, net in net mode (where a
	// negative Pos is a short).
	PosSide string `json:"posSide"`
	// Pos is in contracts for SWAP/FUTURES/OPTION and in PosCcy for MARGIN.
	Pos         Text   `json:"pos"`
	PosCcy      string `json:"posCcy"`
	AvailPos    Text   `json:"availPos"`
	AvgPx       Text   `json:"avgPx"`
	MarkPx      Text   `json:"markPx"`
	Last        Text   `json:"last"`
	LiqPx       Text   `json:"liqPx"`
	BePx        Text   `json:"bePx"`
	Upl         Text   `json:"upl"`
	UplRatio    Text   `json:"uplRatio"`
	Lever       Text   `json:"lever"`
	Imr         Text   `json:"imr"`
	Margin      Text   `json:"margin"`
	Mmr         Text   `json:"mmr"`
	MgnRatio    Text   `json:"mgnRatio"`
	NotionalUsd Text   `json:"notionalUsd"`
	Adl         Text   `json:"adl"`
	Ccy         string `json:"ccy"`
	RealizedPnl Text   `json:"realizedPnl"`
	Fee         Text   `json:"fee"`
	FundingFee  Text   `json:"fundingFee"`
	CTime       Text   `json:"cTime"`
	UTime       Text   `json:"uTime"`
}

// Positions returns every open position (MARGIN, SWAP, FUTURES, OPTION).
func (c *Client) Positions(ctx context.Context) ([]Position, error) {
	var response []Position
	err := c.call(ctx, http.MethodGet, "/api/v5/account/positions", nil, nil, &response)
	return response, err
}

// FundingBalance is one currency of the funding account.
type FundingBalance struct {
	Ccy       string `json:"ccy"`
	Bal       Text   `json:"bal"`
	FrozenBal Text   `json:"frozenBal"`
	AvailBal  Text   `json:"availBal"`
}

// FundingBalances returns the funding account (deposits, withdrawals, P2P).
func (c *Client) FundingBalances(ctx context.Context) ([]FundingBalance, error) {
	var response []FundingBalance
	err := c.call(ctx, http.MethodGet, "/api/v5/asset/balances", nil, nil, &response)
	return response, err
}

// SavingsBalance is one currency in Simple Earn Flexible (savings).
type SavingsBalance struct {
	Ccy        string `json:"ccy"`
	Amt        Text   `json:"amt"`
	Earnings   Text   `json:"earnings"`
	LoanAmt    Text   `json:"loanAmt"`
	PendingAmt Text   `json:"pendingAmt"`
	Rate       Text   `json:"rate"`
}

// SavingsBalances returns the Simple Earn Flexible balances.
func (c *Client) SavingsBalances(ctx context.Context) ([]SavingsBalance, error) {
	var response []SavingsBalance
	err := c.call(ctx, http.MethodGet, "/api/v5/finance/savings/balance", nil, nil, &response)
	return response, err
}
