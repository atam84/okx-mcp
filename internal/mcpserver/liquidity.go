package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

type LiquidityInput struct {
	Pairs            []string `json:"pairs" jsonschema:"1 to 100 distinct Spot USDT pairs to check, for example BTC-USDT and SOL-USDT"`
	SizeUSDT         string   `json:"size_usdt,omitempty" jsonschema:"positive decimal notional in USDT, default 500"`
	MinVolume24hUSDT string   `json:"min_volume_24h_usdt,omitempty" jsonschema:"minimum 24h quote volume in USDT, default 50000000"`
	MaxSpreadBps     string   `json:"max_spread_bps,omitempty" jsonschema:"maximum bid/ask spread in basis points relative to midpoint, default 2"`
}

type LiquidityScan struct {
	GeneratedAt      time.Time         `json:"generated_at"`
	SizeUSDT         string            `json:"size_usdt"`
	MinVolume24hUSDT string            `json:"min_volume_24h_usdt"`
	MaxSpreadBps     string            `json:"max_spread_bps"`
	MinLevelUSDT     string            `json:"min_level_usdt" jsonschema:"required notional on each side at the best price, five times size_usdt"`
	Evaluated        int               `json:"evaluated" jsonschema:"pairs with usable data, including those rejected by the filters"`
	Passed           int               `json:"passed"`
	Results          []LiquidityResult `json:"results" jsonschema:"in request order, not ranked"`
}

type LiquidityResult struct {
	Instrument    string     `json:"instrument"`
	ObservedAt    *time.Time `json:"observed_at" jsonschema:"UTC ticker timestamp when known"`
	Status        string     `json:"status" jsonschema:"passed, rejected or unavailable"`
	Reasons       []string   `json:"reasons"`
	Volume24hUSDT string     `json:"volume_24h_usdt,omitempty"`
	SpreadBps     string     `json:"spread_bps,omitempty"`
	LevelUSDT     string     `json:"level_usdt,omitempty" jsonschema:"smaller of bid price times bid size and ask price times ask size, in USDT"`
}

type liquidityLimits struct {
	volume, spread, level *big.Rat
}

type spotObservation struct {
	instrument *okx.Instrument
	ticker     *okx.Ticker
	duplicate  bool
}

func (s *service) scanSpotLiquidity(ctx context.Context, _ *mcp.CallToolRequest, in LiquidityInput) (*mcp.CallToolResult, LiquidityScan, error) {
	out, limits, err := liquidityRequest(in)
	if err != nil {
		return nil, out, err
	}
	err = s.fillLiquidity(ctx, &out, limits)
	return nil, out, err
}

func liquidityRequest(in LiquidityInput) (LiquidityScan, liquidityLimits, error) {
	var out LiquidityScan
	if len(in.Pairs) == 0 || len(in.Pairs) > 100 {
		return out, liquidityLimits{}, fmt.Errorf("provide 1 to 100 Spot USDT pairs")
	}
	seen := map[string]bool{}
	for _, pair := range in.Pairs {
		id := strings.ToUpper(strings.TrimSpace(pair))
		if !spotUSDTPair.MatchString(id) || id == "USDT-USDT" {
			return out, liquidityLimits{}, fmt.Errorf("expected a Spot USDT pair such as BTC-USDT, got %q", pair)
		}
		if seen[id] {
			return out, liquidityLimits{}, fmt.Errorf("duplicate pair %s", id)
		}
		seen[id] = true
		out.Results = append(out.Results, LiquidityResult{Instrument: id, Reasons: []string{}})
	}

	out.SizeUSDT = cmp.Or(strings.TrimSpace(in.SizeUSDT), "500")
	out.MinVolume24hUSDT = cmp.Or(strings.TrimSpace(in.MinVolume24hUSDT), "50000000")
	out.MaxSpreadBps = cmp.Or(strings.TrimSpace(in.MaxSpreadBps), "2")
	size := marketDecimal(out.SizeUSDT)
	if size == nil || size.Sign() <= 0 {
		return out, liquidityLimits{}, fmt.Errorf("size_usdt must be a positive decimal")
	}
	limits := liquidityLimits{
		volume: marketDecimal(out.MinVolume24hUSDT),
		spread: marketDecimal(out.MaxSpreadBps),
		level:  mul(size, big.NewRat(5, 1)),
	}
	if limits.volume == nil || limits.spread == nil {
		return out, liquidityLimits{}, fmt.Errorf("min_volume_24h_usdt and max_spread_bps must be non-negative decimals")
	}
	out.MinLevelUSDT = portfolio.FormatDecimal(limits.level, 20)

	return out, limits, nil
}

func (s *service) fillLiquidity(ctx context.Context, out *LiquidityScan, limits liquidityLimits) error {
	rows := make(map[string]*spotObservation, len(out.Results))
	for _, row := range out.Results {
		rows[row.Instrument] = &spotObservation{}
	}
	if err := s.loadSpotRows(ctx, rows); err != nil {
		return err
	}
	out.GeneratedAt = s.opts.Now().UTC()
	for i := range out.Results {
		result := &out.Results[i]
		row := rows[result.Instrument]
		if reason := row.measure(result, limits, out.GeneratedAt); reason != "" {
			result.Status = "unavailable"
			result.Reasons = []string{reason}
			continue
		}
		out.Evaluated++
		if len(result.Reasons) == 0 {
			result.Status = "passed"
			out.Passed++
		} else {
			result.Status = "rejected"
		}
	}
	return nil
}

// loadSpotRows populates an explicit selection or discovers all Spot USDT pairs.
func (s *service) loadSpotRows(ctx context.Context, rows map[string]*spotObservation) error {
	// Fetch both public lists once per scan. The portfolio cache can retain
	// stale quotes or instrument states and its ID maps collapse duplicates.
	instruments, err := s.ex.Instruments(ctx, okx.InstSpot)
	if err != nil {
		return fmt.Errorf("spot instruments: %w", err)
	}
	tickers, err := s.ex.Tickers(ctx, okx.InstSpot)
	if err != nil {
		return fmt.Errorf("spot tickers: %w", err)
	}
	all := len(rows) == 0
	for i := range instruments {
		id := instruments[i].InstID
		if all && spotUSDTPair.MatchString(id) && id != "USDT-USDT" && rows[id] == nil {
			rows[id] = &spotObservation{}
		}
		if row := rows[instruments[i].InstID]; row != nil {
			row.duplicate = row.instrument != nil
			row.instrument = &instruments[i]
		}
	}
	for i := range tickers {
		if row := rows[tickers[i].InstID]; row != nil {
			row.duplicate = row.duplicate || row.ticker != nil
			row.ticker = &tickers[i]
		}
	}
	return nil
}

func (row spotObservation) validate(result *LiquidityResult, now time.Time) string {
	inst, quote := row.instrument, row.ticker
	switch {
	case row.duplicate:
		return "duplicate_data"
	case inst == nil:
		return "missing_instrument"
	case inst.InstType != okx.InstSpot || inst.QuoteCcy != "USDT" || inst.BaseCcy+"-USDT" != inst.InstID:
		return "invalid_instrument"
	case inst.State != "live":
		return "inactive_instrument"
	case quote == nil:
		return "missing_ticker"
	case quote.InstType != okx.InstSpot:
		return "invalid_ticker"
	}
	for _, rule := range []okx.Text{inst.TickSz, inst.LotSz, inst.MinSz} {
		if n := marketDecimal(string(rule)); n == nil || n.Sign() <= 0 {
			return "invalid_rules"
		}
	}
	return validateTicker(quote, result, &now)
}

func validateTicker(quote *okx.Ticker, result *LiquidityResult, now *time.Time) string {
	ms, err := strconv.ParseInt(string(quote.Ts), 10, 64)
	if err != nil || ms <= 0 || ms > 253402300799999 { // Last millisecond representable in RFC 3339.
		return "invalid_timestamp"
	}
	at := time.UnixMilli(ms).UTC()
	result.ObservedAt = &at
	if now != nil {
		switch age := now.Sub(at); {
		case age > 15*time.Second:
			return "stale_ticker"
		case age < -2*time.Second:
			return "future_ticker"
		}
	}

	volume := marketDecimal(string(quote.VolCcy24h))
	if volume == nil {
		return "invalid_volume"
	}
	result.Volume24hUSDT = string(quote.VolCcy24h)
	return ""
}

// measure returns a data-quality failure separately from threshold rejections.
// Only a complete, fresh observation may be compared with the limits.
func (row spotObservation) measure(result *LiquidityResult, limits liquidityLimits, now time.Time) string {
	if reason := row.validate(result, now); reason != "" {
		return reason
	}
	return measureBook(row.ticker, result, limits)
}

func measureBook(quote *okx.Ticker, result *LiquidityResult, limits liquidityLimits) string {
	volume := marketDecimal(result.Volume24hUSDT)
	bid, ask := marketDecimal(string(quote.BidPx)), marketDecimal(string(quote.AskPx))
	bidSz, askSz := marketDecimal(string(quote.BidSz)), marketDecimal(string(quote.AskSz))
	for _, value := range []*big.Rat{bid, ask, bidSz, askSz} {
		if value == nil || value.Sign() <= 0 {
			return "invalid_book"
		}
	}
	if bid.Cmp(ask) >= 0 {
		return "crossed_book"
	}

	// Spread in basis points relative to the midpoint. Round only for display.
	spread := mul(big.NewRat(20000, 1), new(big.Rat).Sub(ask, bid))
	spread.Quo(spread, new(big.Rat).Add(ask, bid))
	level, askLevel := mul(bid, bidSz), mul(ask, askSz)
	if askLevel.Cmp(level) < 0 {
		level = askLevel
	}
	result.SpreadBps = portfolio.FormatDecimal(spread, 8)
	result.LevelUSDT = portfolio.FormatDecimal(level, 8)
	if volume.Cmp(limits.volume) < 0 {
		result.Reasons = append(result.Reasons, "low_volume")
	}
	if spread.Cmp(limits.spread) > 0 {
		result.Reasons = append(result.Reasons, "wide_spread")
	}
	if level.Cmp(limits.level) < 0 {
		result.Reasons = append(result.Reasons, "insufficient_level")
	}
	return ""
}

// TickerFilter checks prices, sizes and volume for illustrative ticker-only
// simulations. It cannot establish instrument eligibility for trading.
type TickerFilter struct{ limits liquidityLimits }

func NewTickerFilter(in LiquidityInput) (*TickerFilter, error) {
	_, limits, err := liquidityRequest(in)
	if err != nil {
		return nil, err
	}
	return &TickerFilter{limits}, nil
}

// Measure skips freshness checks only for historical samples (now == nil).
func (f *TickerFilter) Measure(q okx.Ticker, now *time.Time) LiquidityResult {
	r := LiquidityResult{Instrument: q.InstID, Status: "unavailable"}
	reason := "invalid_ticker"
	if q.InstType == okx.InstSpot && spotUSDTPair.MatchString(q.InstID) {
		reason = validateTicker(&q, &r, now)
		if reason == "" {
			reason = measureBook(&q, &r, f.limits)
		}
	}
	switch {
	case reason != "":
		r.Reasons = []string{reason}
	case len(r.Reasons) > 0:
		r.Status = "rejected"
	default:
		r.Status = "passed"
	}
	return r
}
