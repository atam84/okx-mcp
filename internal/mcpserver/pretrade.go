package mcpserver

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"

	"okx-mcp/internal/okx"
)

const DefaultRiskUSDT = "5"

type entryPlan struct {
	Reason  string `json:"reason" jsonschema:"user-approved entry rationale, not sent to the exchange"`
	MaxSize string `json:"max_size" jsonschema:"maximum total size in the same units as the order"`
	Stop    string `json:"invalidation_price" jsonschema:"adverse price where the plan is invalid, not an instruction to place a stop"`
	CostBps int    `json:"cost_bps" jsonschema:"positive round-trip cost allowance including slippage in basis points"`
	Budget  string `json:"budget_usdt" jsonschema:"maximum planned loss in USDT"`
}

func (s *service) riskCap() *big.Rat {
	if s.opts.MaxRiskUSDT != nil {
		return s.opts.MaxRiskUSDT
	}
	cap, _, _ := positiveDecimal("risk", DefaultRiskUSDT)
	return cap
}

// Only the estimate is checked. Gaps, slippage and unfilled exits may cost more.
func (s *service) planRisk(p *entryPlan, inst okx.Instrument, side string, size, ref, value *big.Rat, stops ...okx.AttachedAlgo) (*big.Rat, error) {
	if p == nil || strings.TrimSpace(p.Reason) == "" || len(p.Reason) > 500 {
		return nil, fmt.Errorf("plan required with a concise reason")
	}
	if size == nil || ref == nil || value == nil || size.Sign() <= 0 || ref.Sign() <= 0 || value.Sign() <= 0 || side != "buy" && side != "sell" {
		return nil, fmt.Errorf("plan missing order reference")
	}
	maxSize, _, err := positiveDecimal("max_size", p.MaxSize)
	if err != nil || size.Cmp(maxSize) > 0 {
		return nil, fmt.Errorf("plan max_size exceeded or invalid")
	}
	stop, _, err := positiveDecimal("invalidation_price", p.Stop)
	if err != nil || checkTick(inst, stop, "invalidation_price") != nil || side == "buy" && stop.Cmp(ref) >= 0 || side == "sell" && stop.Cmp(ref) <= 0 {
		return nil, fmt.Errorf("plan invalidation_price must be on the adverse side and tick-aligned")
	}
	for _, a := range stops {
		if a.SlTriggerPx == "" && a.SlOrdPx == "" {
			continue
		}
		trigger, _, err := positiveDecimal("stop trigger", string(a.SlTriggerPx))
		if err != nil || trigger.Cmp(stop) != 0 {
			return nil, fmt.Errorf("plan invalidation_price differs from attached stop")
		}
	}
	lossPrice := stop
	for _, a := range stops {
		if a.SlOrdPx == "" || a.SlOrdPx == "-1" {
			continue
		}
		lim, _, err := positiveDecimal("stop limit", string(a.SlOrdPx))
		if err != nil {
			return nil, fmt.Errorf("plan invalid stop limit")
		}
		if side == "buy" && lim.Cmp(lossPrice) < 0 || side == "sell" && lim.Cmp(lossPrice) > 0 {
			lossPrice = lim
		}
	}
	budget, _, err := positiveDecimal("budget_usdt", p.Budget)
	if err != nil || budget.Cmp(s.riskCap()) > 0 || p.CostBps < 1 || p.CostBps >= 10000 {
		return nil, fmt.Errorf("plan budget_usdt or cost_bps outside limits")
	}
	fraction := new(big.Rat).Sub(ref, lossPrice)
	fraction.Abs(fraction).Quo(fraction, ref)
	fraction.Add(fraction, big.NewRat(int64(p.CostBps), 10000))
	loss := new(big.Rat).Mul(value, fraction)
	if loss.Cmp(budget) > 0 {
		return nil, fmt.Errorf("plan estimated loss exceeds budget_usdt")
	}
	return loss, nil
}

// Never log arguments, credentials, response bodies or remote error strings.
func (s *service) auditRefusal(tool string, sent *bool, failure *error) {
	if *sent || *failure == nil {
		return
	}
	reason := "order_validation"
	for _, code := range []string{"strategy budget", "journal", "closes", "plan required", "plan max_size", "plan invalidation_price", "plan budget_usdt", "plan estimated loss", "combined risk", "drawdown", "per-order limit", "tick size", "lot size", "minimum", "permission", "positive decimal", "plan missing", "plan invalid", "size", "price", "instrument", "position", "order_type", "side", "margin"} {
		if strings.Contains((*failure).Error(), code) {
			reason = code
			break
		}
	}
	dir, err := s.riskDir()
	if err == nil {
		err = os.MkdirAll(dir, 0700)
	}
	if err == nil {
		var f *os.File
		f, err = os.OpenFile(filepath.Join(dir, "refusals.jsonl"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
		if err == nil {
			err = json.NewEncoder(f).Encode(map[string]any{"at_ms": s.opts.Now().UnixMilli(), "tool": tool, "demo": s.opts.Demo, "reason": reason})
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
		}
	}
	if err != nil {
		*failure = fmt.Errorf("refusal log unavailable: %w", *failure)
	}
}
