package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

// Fee levels change rarely; one read a day keeps plans close to the account.
const feeRatesTTL = 24 * time.Hour

type feeInput struct {
	Instrument string `json:"instrument,omitempty" jsonschema:"Spot pair such as BTC-USDT or linear perpetual swap such as BTC-USDT-SWAP; omit for the whole instrument type"`
	Type       string `json:"instrument_type,omitempty" jsonschema:"SPOT (default) or SWAP when no instrument is given"`
}

type FeeRate struct {
	Scope    string `json:"scope" jsonschema:"usdt_pairs or usdc_and_crypto_pairs (Spot), usdt_margined or usdc_margined (swaps), or group:ID"`
	MakerBps string `json:"maker_cost_bps" jsonschema:"commission in basis points; negative is a rebate"`
	TakerBps string `json:"taker_cost_bps" jsonschema:"commission in basis points; negative is a rebate"`
}

type FeeReport struct {
	Environment       string    `json:"environment"`
	InstrumentType    string    `json:"instrument_type"`
	Instrument        string    `json:"instrument,omitempty"`
	Level             string    `json:"level"`
	Rates             []FeeRate `json:"rates"`
	Applicable        string    `json:"applicable_scope,omitempty" jsonschema:"the scope that applies to the instrument, when it can be determined"`
	RoundTripTakerBps string    `json:"round_trip_taker_bps,omitempty" jsonschema:"twice the applicable taker cost: a starting cost_bps for a plan, before spread and slippage"`
	ObservedAt        time.Time `json:"observed_at"`
	Cached            bool      `json:"cached"`
	CachedUntil       time.Time `json:"cached_until"`
}

type feeEntry struct {
	report FeeReport
	until  time.Time
}

var feeRatePattern = regexp.MustCompile(`^-?0(\.[0-9]{1,20})?$`)

// feeCost turns an OKX rate (negative for a commission) into a cost in basis
// points. A rate above 5 percent either way is rejected as implausible.
func feeCost(raw okx.Text) (*big.Rat, bool) {
	text := strings.TrimSpace(string(raw))
	rate, ok := new(big.Rat).SetString(text)
	if !feeRatePattern.MatchString(text) || !ok || new(big.Rat).Abs(rate).Cmp(big.NewRat(5, 100)) > 0 {
		return nil, false
	}
	return rate.Mul(rate, big.NewRat(-10000, 1)), true
}

func (s *service) getFeeRates(ctx context.Context, _ *mcp.CallToolRequest, in feeInput) (*mcp.CallToolResult, FeeReport, error) {
	var zero FeeReport
	kind := strings.ToUpper(strings.TrimSpace(in.Type))
	id, family := "", ""
	if strings.TrimSpace(in.Instrument) != "" {
		var err error
		if id, err = parseInstrument(in.Instrument); err != nil {
			return nil, zero, err
		}
		inferred := instTypeOf(id)
		if kind != "" && kind != inferred {
			return nil, zero, fmt.Errorf("instrument_type does not match the instrument")
		}
		kind = inferred
		if kind == okx.InstSwap {
			family = strings.TrimSuffix(id, "-SWAP")
		}
	}
	if kind == "" {
		kind = okx.InstSpot
	}
	if kind != okx.InstSpot && kind != okx.InstSwap || kind == okx.InstSwap && family != "" && !strings.HasSuffix(family, "-USDT") && !strings.HasSuffix(family, "-USDC") {
		return nil, zero, fmt.Errorf("fee rates cover Spot pairs and linear USDT or USDC perpetual swaps")
	}
	if _, err := s.requireKey(ctx); err != nil {
		return nil, zero, err
	}
	now := s.opts.Now()
	key := kind + "/" + id
	s.feeMu.Lock()
	entry, ok := s.fees[key]
	s.feeMu.Unlock()
	if ok && now.Before(entry.until) {
		entry.report.Cached = true
		return nil, entry.report, nil
	}
	group := ""
	if id != "" {
		inst, err := s.lookupInstrument(ctx, id)
		if err != nil {
			return nil, zero, err
		}
		group = inst.GroupID
	}
	spotID := ""
	if kind == okx.InstSpot {
		spotID = id
	}
	raw, err := s.ex.FeeRates(ctx, kind, spotID, family)
	if err != nil {
		return nil, zero, err
	}
	out := FeeReport{Environment: "live", InstrumentType: kind, Instrument: id, Level: raw.Level, Rates: []FeeRate{}, ObservedAt: now.UTC(), CachedUntil: now.Add(feeRatesTTL).UTC()}
	if s.opts.Demo {
		out.Environment = "demo"
	}
	if ms, err := strconv.ParseInt(string(raw.Ts), 10, 64); err == nil && ms > 0 {
		out.ObservedAt = time.UnixMilli(ms).UTC()
	}
	takers := map[string]*big.Rat{}
	add := func(scope string, maker, taker okx.Text) error {
		if maker == "" && taker == "" {
			return nil
		}
		m, okM := feeCost(maker)
		t, okT := feeCost(taker)
		if !okM || !okT {
			return fmt.Errorf("invalid OKX fee rate for %s", scope)
		}
		out.Rates = append(out.Rates, FeeRate{Scope: scope, MakerBps: preciseDecimal(m), TakerBps: preciseDecimal(t)})
		takers[scope] = t
		return nil
	}
	pairs := [][3]any{{"usdt_pairs", raw.Maker, raw.Taker}, {"usdc_and_crypto_pairs", raw.MakerUSDC, raw.TakerUSDC}}
	if kind == okx.InstSwap {
		// The plain maker and taker of contracts are crypto-margined: out of scope.
		pairs = [][3]any{{"usdt_margined", raw.MakerU, raw.TakerU}, {"usdc_margined", raw.MakerUSDC, raw.TakerUSDC}}
	}
	for _, p := range pairs {
		if err := add(p[0].(string), p[1].(okx.Text), p[2].(okx.Text)); err != nil {
			return nil, zero, err
		}
	}
	for _, g := range raw.Groups {
		if g.GroupID == "" || len(g.GroupID) > 32 {
			return nil, zero, fmt.Errorf("invalid OKX fee group")
		}
		if err := add("group:"+g.GroupID, g.Maker, g.Taker); err != nil {
			return nil, zero, err
		}
	}
	if id != "" {
		// The instrument's own fee group first, then a single group, then the
		// legacy rate for its quote or margin currency.
		quote := strings.Split(id, "-")[1]
		candidates := []string{"group:" + group}
		if len(raw.Groups) == 1 {
			candidates = append(candidates, "group:"+raw.Groups[0].GroupID)
		}
		switch {
		case kind == okx.InstSpot && quote == "USDT":
			candidates = append(candidates, "usdt_pairs")
		case kind == okx.InstSpot:
			candidates = append(candidates, "usdc_and_crypto_pairs")
		case quote == "USDT":
			candidates = append(candidates, "usdt_margined")
		default:
			candidates = append(candidates, "usdc_margined")
		}
		for _, scope := range candidates {
			if t, ok := takers[scope]; ok {
				out.Applicable = scope
				out.RoundTripTakerBps = preciseDecimal(new(big.Rat).Mul(t, big.NewRat(2, 1)))
				break
			}
		}
	}
	s.feeMu.Lock()
	if s.fees == nil {
		s.fees = map[string]feeEntry{}
	}
	s.fees[key] = feeEntry{report: out, until: now.Add(feeRatesTTL)}
	s.feeMu.Unlock()
	return nil, out, nil
}
