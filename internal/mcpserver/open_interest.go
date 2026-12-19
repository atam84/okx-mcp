package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

type interestInput struct {
	Instrument string `json:"instrument" jsonschema:"OKX perpetual swap or dated future, e.g. BTC-USDT-SWAP"`
	Period     string `json:"period,omitempty" jsonschema:"5m (default), 15m, 30m, 1h, 2h, 4h or 1d (UTC)"`
	Limit      *int   `json:"limit,omitempty" jsonschema:"historical points, 0 to 100, default 12. Zero requests only the current snapshot"`
}

type InterestPoint struct {
	At        time.Time `json:"at"`
	Contracts string    `json:"contracts"`
	Coin      string    `json:"coin_quantity"`
	USD       string    `json:"value_usd"`
}

type InterestReport struct {
	Instrument     string          `json:"instrument"`
	InstrumentType string          `json:"instrument_type"`
	Coin           string          `json:"coin"`
	Current        InterestPoint   `json:"current"`
	Period         string          `json:"period"`
	Limit          int             `json:"limit"`
	History        []InterestPoint `json:"history" jsonschema:"observed historical points oldest first, separate from the current snapshot"`
	Complete       bool            `json:"history_complete" jsonschema:"requested point count and regular spacing between returned points"`
	Change         string          `json:"change_contracts,omitempty" jsonschema:"current minus oldest historical observation"`
	ChangePct      *string         `json:"change_pct,omitempty" jsonschema:"contract change as a percent of the oldest point, omitted for a zero baseline"`
}

func derivativeID(raw string) (string, string, error) {
	id, err := parseInstrument(raw)
	if err == nil {
		kind := instTypeOf(id)
		switch kind {
		case okx.InstSwap:
			return id, kind, nil
		case okx.InstFutures:
			if _, err := time.Parse("060102", strings.Split(id, "-")[2]); err == nil {
				return id, kind, nil
			}
		}
	}
	return "", "", fmt.Errorf("instrument must be a perpetual swap or dated future such as BTC-USDT-SWAP or BTC-USD-270326")
}

func exchangeTime(raw okx.Text) (time.Time, error) {
	ms, err := strconv.ParseInt(string(raw), 10, 64)
	if err != nil || ms <= 0 || ms > 253402300799999 {
		return time.Time{}, fmt.Errorf("invalid OKX millisecond timestamp")
	}
	return time.UnixMilli(ms).UTC(), nil
}

func interestPoint(r okx.OpenInterest) (InterestPoint, error) {
	at, err := exchangeTime(r.Ts)
	if err != nil {
		return InterestPoint{}, err
	}
	for _, v := range []okx.Text{r.Contracts, r.Coin, r.USD} {
		if marketDecimal(string(v)) == nil {
			return InterestPoint{}, fmt.Errorf("invalid OKX open interest amount")
		}
	}
	return InterestPoint{At: at, Contracts: string(r.Contracts), Coin: string(r.Coin), USD: string(r.USD)}, nil
}

var interestPeriods = map[string]struct {
	api  string
	step time.Duration
}{
	"5m": {"5m", 5 * time.Minute}, "15m": {"15m", 15 * time.Minute}, "30m": {"30m", 30 * time.Minute},
	"1h": {"1H", time.Hour}, "2h": {"2H", 2 * time.Hour}, "4h": {"4H", 4 * time.Hour}, "1d": {"1Dutc", 24 * time.Hour},
}

func (s *service) getOpenInterest(ctx context.Context, _ *mcp.CallToolRequest, in interestInput) (*mcp.CallToolResult, InterestReport, error) {
	var zero InterestReport
	id, kind, err := derivativeID(in.Instrument)
	if err != nil {
		return nil, zero, err
	}
	period := strings.ToLower(strings.TrimSpace(in.Period))
	if period == "" {
		period = "5m"
	}
	interval, ok := interestPeriods[period]
	if !ok {
		return nil, zero, fmt.Errorf("period must be 5m, 15m, 30m, 1h, 2h, 4h or 1d")
	}
	limit := 12
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 0 || limit > 100 {
		return nil, zero, fmt.Errorf("limit must be between 0 and 100")
	}
	coin, _ := baseQuote(id)
	out := InterestReport{Instrument: id, InstrumentType: kind, Coin: coin, Period: period, Limit: limit, History: []InterestPoint{}, Complete: true}
	// Request the live observation last so a new interval cannot appear after it.
	if limit > 0 {
		history, err := s.ex.OpenInterestHistory(ctx, id, interval.api, limit)
		if err != nil {
			return nil, zero, err
		}
		if len(history) > limit {
			return nil, zero, fmt.Errorf("unexpected open interest history length")
		}
		out.Complete = len(history) == limit
		for _, r := range history {
			p, err := interestPoint(r)
			if err != nil {
				return nil, zero, err
			}
			out.History = append(out.History, p)
		}
		slices.SortFunc(out.History, func(a, b InterestPoint) int { return a.At.Compare(b.At) })
		for i := 1; i < len(out.History); i++ {
			diff := out.History[i].At.Sub(out.History[i-1].At)
			if diff == 0 {
				return nil, zero, fmt.Errorf("duplicate open interest timestamp")
			}
			if diff != interval.step {
				out.Complete = false
			}
		}
	}
	current, err := s.ex.OpenInterest(ctx, kind, id)
	if err != nil {
		return nil, zero, err
	}
	out.Current, err = interestPoint(current)
	if err != nil {
		return nil, zero, err
	}
	if n := len(out.History); n > 0 {
		if out.History[n-1].At.After(out.Current.At) {
			return nil, zero, fmt.Errorf("open interest history newer than current snapshot")
		}
		start, end := marketDecimal(out.History[0].Contracts), marketDecimal(out.Current.Contracts)
		out.Change = preciseDecimal(new(big.Rat).Sub(end, start))
		if start.Sign() > 0 {
			out.ChangePct = fixed(pctChangeRat(end, start), 8)
		}
	}
	return nil, out, nil
}
