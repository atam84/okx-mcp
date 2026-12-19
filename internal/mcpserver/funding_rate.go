package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

type fundingRateInput struct {
	Instrument string `json:"instrument" jsonschema:"OKX perpetual swap such as BTC-USDT-SWAP"`
	Limit      *int   `json:"limit,omitempty" jsonschema:"historical settlements from 0 to 400, default 12. Zero requests only the forecast"`
}

type FundingSettlement struct {
	At       time.Time `json:"at"`
	Forecast string    `json:"forecast_rate,omitempty" jsonschema:"historical forecast as a decimal fraction, when available"`
	Realized string    `json:"realized_rate,omitempty" jsonschema:"actual rate as a decimal fraction, omitted if unavailable"`
}

type FundingReport struct {
	Instrument  string              `json:"instrument"`
	AsOf        time.Time           `json:"as_of" jsonschema:"time of the public OKX snapshot"`
	Forecast    string              `json:"forecast_rate" jsonschema:"predicted decimal fraction for funding_at, not a percentage or a realized rate"`
	FundingAt   time.Time           `json:"funding_at" jsonschema:"settlement to which forecast_rate applies"`
	FollowingAt *time.Time          `json:"following_funding_at,omitempty" jsonschema:"projected subsequent settlement when provided by OKX"`
	Limit       int                 `json:"limit"`
	History     []FundingSettlement `json:"history" jsonschema:"historical settlements oldest first. Funding intervals may vary"`
}

func validFundingRate(value okx.Text) bool {
	return decimalPattern.MatchString(strings.TrimPrefix(string(value), "-"))
}

func (s *service) getFundingRate(ctx context.Context, _ *mcp.CallToolRequest, in fundingRateInput) (*mcp.CallToolResult, FundingReport, error) {
	var zero FundingReport
	id, kind, err := derivativeID(in.Instrument)
	if err != nil || kind != okx.InstSwap {
		return nil, zero, fmt.Errorf("instrument must be a perpetual swap such as BTC-USDT-SWAP")
	}
	limit := 12
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 0 || limit > 400 {
		return nil, zero, fmt.Errorf("limit must be between 0 and 400")
	}
	out := FundingReport{Instrument: id, Limit: limit, History: []FundingSettlement{}}
	if limit > 0 {
		rows, err := s.ex.FundingRateHistory(ctx, id, limit)
		if err != nil {
			return nil, zero, err
		}
		if len(rows) > limit {
			return nil, zero, fmt.Errorf("unexpected funding history length")
		}
		for _, r := range rows {
			at, err := exchangeTime(r.FundingTime)
			if err != nil {
				return nil, zero, err
			}
			if (r.Rate == "" && r.RealizedRate == "") || (r.Rate != "" && !validFundingRate(r.Rate)) || (r.RealizedRate != "" && !validFundingRate(r.RealizedRate)) {
				return nil, zero, fmt.Errorf("invalid historical funding rate")
			}
			out.History = append(out.History, FundingSettlement{At: at, Forecast: string(r.Rate), Realized: string(r.RealizedRate)})
		}
		slices.SortFunc(out.History, func(a, b FundingSettlement) int { return a.At.Compare(b.At) })
		for i := 1; i < len(out.History); i++ {
			if out.History[i-1].At.Equal(out.History[i].At) {
				return nil, zero, fmt.Errorf("duplicate funding settlement time")
			}
		}
	}
	r, err := s.ex.FundingRate(ctx, id)
	if err != nil {
		return nil, zero, err
	}
	out.AsOf, err = exchangeTime(r.Ts)
	if err != nil {
		return nil, zero, err
	}
	if n := len(out.History); n > 0 && out.History[n-1].At.After(out.AsOf) {
		return nil, zero, fmt.Errorf("funding history newer than current snapshot")
	}
	if !validFundingRate(r.Rate) {
		return nil, zero, fmt.Errorf("missing or invalid funding forecast")
	}
	out.Forecast = string(r.Rate)
	// OKX fundingTime is the forecast's settlement. nextFundingTime
	// refers to the following period, not the imminent settlement.
	out.FundingAt, err = exchangeTime(r.FundingTime)
	if err != nil || !out.FundingAt.After(out.AsOf) || !out.FundingAt.After(s.opts.Now()) {
		return nil, zero, fmt.Errorf("missing or expired funding deadline, request a new snapshot")
	}
	if r.NextFundingTime != "" {
		at, err := exchangeTime(r.NextFundingTime)
		if err != nil || !at.After(out.FundingAt) {
			return nil, zero, fmt.Errorf("invalid following funding deadline")
		}
		out.FollowingAt = &at
	}
	return nil, out, nil
}
