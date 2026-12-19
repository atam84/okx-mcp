package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/okx"
)

type leverageInput struct {
	Instrument string `json:"instrument" jsonschema:"linear USDT or USDC perpetual swap"`
	Side       string `json:"position_side" jsonschema:"net in net mode, long or short in long/short mode"`
}

type changeLeverageInput struct {
	Instrument  string `json:"instrument"`
	Side        string `json:"position_side"`
	Environment string `json:"environment" jsonschema:"demo or live, must match get_leverage"`
	Expected    string `json:"expected_leverage" jsonschema:"previous value returned by get_leverage"`
	Target      int    `json:"leverage" jsonschema:"new whole-number leverage multiplier"`
	Confirmed   bool   `json:"confirmed" jsonschema:"true only after explicit user confirmation of this specific change"`
}

type LeverageInfo struct {
	uid         string
	Instrument  string `json:"instrument"`
	Side        string `json:"position_side"`
	Environment string `json:"environment"`
	MarginMode  string `json:"margin_mode"`
	Current     string `json:"leverage"`
	Maximum     string `json:"instrument_max_leverage"`
	LocalLimit  int    `json:"local_max_leverage" jsonschema:"zero disables changes"`
	Changed     bool   `json:"changed"`
}

func (s *service) readLeverage(ctx context.Context, out *LeverageInfo) error {
	rows, err := s.ex.Leverage(ctx, out.Instrument)
	if err != nil {
		return err
	}
	var value string
	for _, r := range rows {
		if r.InstID != out.Instrument || r.Mode != "isolated" {
			return fmt.Errorf("unexpected leverage instrument or margin mode")
		}
		if r.Side != out.Side && !(r.Side == "" && out.Side == "net") {
			continue
		}
		n := marketDecimal(r.Value)
		if value != "" || n == nil || n.Sign() <= 0 {
			return fmt.Errorf("invalid or ambiguous leverage")
		}
		value = r.Value
	}
	if value == "" {
		return fmt.Errorf("no isolated leverage for this side")
	}
	out.Current = value
	return nil
}

func (s *service) leverageInfo(ctx context.Context, id, side string, write bool) (LeverageInfo, error) {
	var out LeverageInfo
	id, kind, err := derivativeID(id)
	if err != nil || kind != okx.InstSwap || !(strings.HasSuffix(id, "-USDT-SWAP") || strings.HasSuffix(id, "-USDC-SWAP")) {
		return out, fmt.Errorf("expected a linear USDT or USDC perpetual swap")
	}
	if side != "net" && side != "long" && side != "short" {
		return out, fmt.Errorf("expected net, long or short")
	}
	permission := s.requireKey
	if write {
		permission = s.requireTradeKey
	}
	cfg, err := permission(ctx)
	if err != nil {
		return out, err
	}
	if cfg.AcctLv != okx.AcctFutures && cfg.AcctLv != okx.AcctMultiCurrency {
		return out, fmt.Errorf("isolated leverage requires futures or multi-currency account mode")
	}
	if !(cfg.PosMode == "net_mode" && side == "net" || longShort(cfg) && side != "net") {
		return out, fmt.Errorf("position_side must match the account position mode")
	}
	inst, err := s.tradableInstrument(ctx, id)
	if err != nil {
		return out, err
	}
	maxValue := marketDecimal(string(inst.Lever))
	if inst.InstType != okx.InstSwap || inst.CtType != "linear" || maxValue == nil || maxValue.Sign() <= 0 {
		return out, fmt.Errorf("cannot verify the linear swap leverage ceiling")
	}
	out = LeverageInfo{uid: cfg.UID, Instrument: id, Side: side, Environment: "live", MarginMode: "isolated", Maximum: string(inst.Lever)}
	if s.opts.Demo {
		out.Environment = "demo"
	}
	if s.opts.Trading {
		out.LocalLimit = s.opts.MaxLeverage
	}
	err = s.readLeverage(ctx, &out)
	return out, err
}

func (s *service) getLeverage(ctx context.Context, _ *mcp.CallToolRequest, in leverageInput) (*mcp.CallToolResult, LeverageInfo, error) {
	out, err := s.leverageInfo(ctx, in.Instrument, in.Side, false)
	return nil, out, err
}

func (s *service) setLeverage(ctx context.Context, _ *mcp.CallToolRequest, in changeLeverageInput) (*mcp.CallToolResult, LeverageInfo, error) {
	var zero LeverageInfo
	if !s.opts.Trading || in.Target < 1 || in.Target > s.opts.MaxLeverage {
		return nil, zero, fmt.Errorf("target outside configured leverage limit")
	}
	expected := marketDecimal(in.Expected)
	if !in.Confirmed || expected == nil || expected.Sign() <= 0 || !(in.Environment == "demo" && s.opts.Demo || in.Environment == "live" && !s.opts.Demo) {
		return nil, zero, fmt.Errorf("confirm the environment and current and requested leverage first")
	}
	// Serialize the read-check-write sequence inside this server. OKX does
	// not provide an atomic compare-and-set against other clients.
	s.leverageMu.Lock()
	defer s.leverageMu.Unlock()
	out, err := s.leverageInfo(ctx, in.Instrument, in.Side, true)
	if err != nil {
		return nil, zero, err
	}
	if marketDecimal(out.Current).Cmp(expected) != 0 {
		return nil, zero, fmt.Errorf("leverage changed, read get_leverage and confirm again")
	}
	target := big.NewRat(int64(in.Target), 1)
	if target.Cmp(marketDecimal(out.Maximum)) > 0 {
		return nil, zero, fmt.Errorf("target exceeds instrument limit")
	}
	if target.Cmp(expected) == 0 {
		return nil, out, nil
	}
	side := out.Side
	if side == "net" {
		side = ""
	}
	if err := s.checkDrawdown(ctx, out.uid, target.Cmp(expected) > 0); err != nil {
		return nil, zero, err
	}
	ack, err := s.ex.SetLeverage(ctx, out.Instrument, side, in.Target)
	if err != nil {
		return nil, zero, fmt.Errorf("check get_leverage before any other change: %w", err)
	}
	if value := marketDecimal(ack.Value); value == nil || value.Cmp(target) != 0 {
		return nil, zero, fmt.Errorf("unexpected acknowledgement, verify with get_leverage before another change")
	}
	if err := s.readLeverage(ctx, &out); err != nil || marketDecimal(out.Current).Cmp(target) != 0 {
		return nil, zero, fmt.Errorf("change acknowledged but unverified, check get_leverage and do not retry automatically")
	}
	out.Changed = true
	return nil, out, nil
}
