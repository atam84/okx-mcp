package okx

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
)

const leveragePath = "/api/v5/account/set-leverage"

var linearSwapID = regexp.MustCompile(`^[A-Z0-9]{1,20}-(USDT|USDC)-SWAP$`)

type Leverage struct {
	InstID string `json:"instId"`
	Mode   string `json:"mgnMode"`
	Side   string `json:"posSide,omitempty"`
	Value  string `json:"lever"`
}

func (c *Client) Leverage(ctx context.Context, id string) ([]Leverage, error) {
	var rows []Leverage
	if !linearSwapID.MatchString(id) {
		return nil, errors.New("expected a USDT or USDC swap")
	}
	err := c.call(ctx, http.MethodGet, "/api/v5/account/leverage-info", url.Values{"instId": {id}, "mgnMode": {"isolated"}}, nil, &rows)
	return rows, err
}

func (c *Client) SetLeverage(ctx context.Context, id, side string, value int) (Leverage, error) {
	req := Leverage{InstID: id, Mode: "isolated", Side: side, Value: strconv.Itoa(value)}
	var rows []Leverage
	if err := c.call(ctx, http.MethodPost, leveragePath, nil, req, &rows); err != nil {
		return Leverage{}, err
	}
	if len(rows) != 1 || rows[0].InstID != id || rows[0].Mode != "isolated" || !(rows[0].Side == side || side == "" && rows[0].Side == "net") {
		return Leverage{}, &TransportError{Path: leveragePath, Reason: "unverified leverage acknowledgement, check current leverage before any further change"}
	}
	return rows[0], nil
}

// Enforce the dedicated opt-in even if a caller bypasses the MCP layer.
func (c *Client) validateLeverage(body any) error {
	req, ok := body.(Leverage)
	value, err := strconv.Atoi(req.Value)
	if !ok || err != nil || value < 1 || value > c.maxLeverage || strconv.Itoa(value) != req.Value ||
		!linearSwapID.MatchString(req.InstID) || req.Mode != "isolated" || (req.Side != "" && req.Side != "long" && req.Side != "short") {
		return errors.New("leverage changes disabled or outside the configured isolated swap limits")
	}
	return nil
}
