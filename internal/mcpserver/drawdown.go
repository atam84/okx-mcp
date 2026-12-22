package mcpserver

import (
	"context"
	"fmt"
	"math/big"
	"os"
	"strconv"

	"okx-mcp/internal/localdata"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/riskstate"
)

const DefaultDrawdownBps = 500

func (s *service) riskDir() (string, error) {
	if s.opts.RiskDir != "" {
		return s.opts.RiskDir, nil
	}
	return localdata.RiskDir("")
}

// Cash sales and exchange-enforced swap exits can only reduce inventory.
// Keep existing notional caps on Spot sales independent of this exemption.
func cashExit(cfg okx.AccountConfig, mode, side string) bool {
	return mode == "cash" && side == "sell" && !isTrue(cfg.EnableSpotBorrow) && !isTrue(cfg.AutoLoan)
}
func (o preparedOrder) increasesRisk() bool {
	return o.result.LimitApplies && !cashExit(o.cfg, o.request.TdMode, o.request.Side)
}

// A single lookup per write (including a mixed batch). A missing or corrupt
// peak in an existing account directory must never reset the baseline.
func (s *service) checkDrawdown(ctx context.Context, uid string, increasing bool) error {
	if !increasing {
		return nil
	}
	limit := s.opts.MaxDrawdownBps
	if limit == 0 {
		limit = DefaultDrawdownBps
	}
	if limit < 1 || limit >= 10000 || uid == "" {
		return fmt.Errorf("drawdown: invalid threshold or unknown account")
	}
	root, err := s.riskDir()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir := riskstate.Dir(root, s.opts.Demo, uid)
	unlock, err := riskstate.Lock(dir)
	if err != nil {
		return fmt.Errorf("drawdown: state unavailable or busy: %w", err)
	}
	defer unlock()
	bal, err := s.ex.Balance(ctx)
	if err != nil {
		return fmt.Errorf("drawdown: equity unavailable: %w", err)
	}
	now := s.opts.Now().UnixMilli()
	at, err := strconv.ParseInt(string(bal.UTime), 10, 64)
	if err != nil || at < now-60000 || at > now+5000 {
		return fmt.Errorf("drawdown: missing or stale account timestamp")
	}
	equity, raw, err := riskstate.Positive("totalEq", string(bal.TotalEq))
	if err != nil {
		return fmt.Errorf("drawdown: %w", err)
	}
	if err = os.Mkdir(dir, 0700); os.IsExist(err) {
		peak, _, err := riskstate.ReadPeak(dir)
		if err != nil {
			return fmt.Errorf("drawdown: %w", err)
		}
		if equity.Cmp(peak) <= 0 {
			floor := new(big.Rat).Mul(peak, big.NewRat(int64(10000-limit), 10000))
			if equity.Cmp(floor) <= 0 {
				return fmt.Errorf("drawdown reached %d bps, risk-increasing orders suspended", limit)
			}
			return nil
		}
	} else if err != nil {
		return err
	}
	return riskstate.WritePeak(dir, raw)
}
