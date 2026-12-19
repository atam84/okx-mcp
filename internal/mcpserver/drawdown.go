package mcpserver

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"

	"okx-mcp/internal/okx"
)

const DefaultDrawdownBps = 500

func (s *service) riskDir() (string, error) {
	if s.opts.RiskDir != "" {
		return s.opts.RiskDir, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "okx-mcp", "risk"), nil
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
	dir := filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%t/%s", s.opts.Demo, uid)))))
	lock := dir + ".lock"
	if err = os.Mkdir(lock, 0700); err != nil {
		return fmt.Errorf("drawdown: state unavailable or busy: %w", err)
	}
	defer os.Remove(lock)
	bal, err := s.ex.Balance(ctx)
	if err != nil {
		return fmt.Errorf("drawdown: equity unavailable: %w", err)
	}
	now := s.opts.Now().UnixMilli()
	at, err := strconv.ParseInt(string(bal.UTime), 10, 64)
	if err != nil || at < now-60000 || at > now+5000 {
		return fmt.Errorf("drawdown: missing or stale account timestamp")
	}
	equity, raw, err := positiveDecimal("totalEq", string(bal.TotalEq))
	if err != nil {
		return fmt.Errorf("drawdown: %w", err)
	}
	path := filepath.Join(dir, "peak-usd")
	if err = os.Mkdir(dir, 0700); os.IsExist(err) {
		data, err := os.ReadFile(path)
		if err != nil || len(data) > 64 {
			return fmt.Errorf("drawdown: unreadable peak")
		}
		peak, _, err := positiveDecimal("peak", string(data))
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
	f, err := os.CreateTemp(dir, ".peak-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
