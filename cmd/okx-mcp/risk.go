package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/mcpserver"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/riskstate"
)

// riskAccount is the read-only part of the OKX client the command needs.
type riskAccount interface {
	AccountConfig(context.Context) (okx.AccountConfig, error)
	Balance(context.Context) (okx.AccountBalance, error)
}

type riskStatus struct {
	Environment string  `json:"environment"`
	Account     string  `json:"account_dir"`
	Peak        *string `json:"peak_usd"`
	Updated     string  `json:"peak_updated,omitempty"`
	Equity      string  `json:"equity_usd"`
	Floor       *string `json:"floor_usd"`
	Drawdown    string  `json:"drawdown_bps"`
	Limit       int     `json:"limit_bps"`
	Suspended   bool    `json:"entries_suspended"`
	Note        string  `json:"note,omitempty"`
}

type riskRebase struct {
	Account  string  `json:"account_dir"`
	Previous *string `json:"previous_peak_usd"`
	Peak     string  `json:"new_peak_usd"`
	Applied  bool    `json:"applied"`
	Journal  string  `json:"journal,omitempty"`
}

// The drawdown baseline can only be lowered here, never through MCP. A
// configuration file cannot supply -confirm.
func runRisk(args []string) error {
	action := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("risk", flag.ContinueOnError)
	dir := configDirFlag(fs)
	demo := demoFlag(fs)
	limit := fs.Int("max-drawdown-bps", mcpserver.DefaultDrawdownBps, "guard threshold for the floor, as given to serve")
	offline := fs.Bool("offline", false, "show: list stored peaks without contacting OKX")
	confirm := fs.Bool("confirm", false, "rebase: replace the peak with current equity (command line only)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if action != "show" && action != "rebase" {
		return errors.New("unknown risk action, see help risk")
	}
	if *confirm && action != "rebase" || *offline && action != "show" {
		return errors.New("-confirm applies to rebase and -offline to show")
	}
	if *limit < 1 || *limit >= 10000 {
		return errors.New("max-drawdown-bps must be between 1 and 9999")
	}
	paths, err := settings(*dir)
	if err != nil {
		return err
	}
	if action == "show" && *offline {
		entries, err := riskstate.List(paths.Risk)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(entries)
	}
	client, _, err := accountClientIn(*dir, *demo)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return riskCommand(ctx, os.Stdout, client, paths.Risk, action, *demo, *confirm, *limit, time.Now())
}

func riskCommand(ctx context.Context, w io.Writer, a riskAccount, root, action string, demo, confirm bool, limit int, now time.Time) error {
	cfg, err := a.AccountConfig(ctx)
	if err != nil {
		return fmt.Errorf("permission check: %w", err)
	}
	if perms := okx.EvaluatePermissions(cfg, true, demo); !perms.Accepted {
		return fmt.Errorf("refusing to read account data: %s", perms.Summary)
	}
	if cfg.UID == "" {
		return errors.New("account UID unavailable")
	}
	bal, err := a.Balance(ctx)
	if err != nil {
		return fmt.Errorf("equity unavailable: %w", err)
	}
	at, err := strconv.ParseInt(string(bal.UTime), 10, 64)
	if err != nil || at < now.UnixMilli()-60000 || at > now.UnixMilli()+5000 {
		return errors.New("missing or stale account timestamp")
	}
	equity, raw, err := riskstate.Positive("totalEq", string(bal.TotalEq))
	if err != nil {
		return err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return err
	}
	dir := riskstate.Dir(root, demo, cfg.UID)
	account := filepath.Base(dir)
	var previous *string
	peak, stored, peakErr := riskstate.ReadPeak(dir)
	if peakErr == nil {
		previous = &stored
	}
	enc := json.NewEncoder(w)
	if action == "show" {
		status := riskStatus{Environment: environment(demo), Account: account, Equity: raw, Drawdown: "0", Limit: limit}
		if peakErr != nil {
			status.Note = "no readable peak: the next risk-increasing order records one, or is refused if the directory exists"
			if _, err := os.Stat(dir); os.IsNotExist(err) {
				status.Note = "no peak yet: the next risk-increasing order records current equity"
			}
			return enc.Encode(status)
		}
		status.Peak = previous
		if info, err := os.Stat(filepath.Join(dir, "peak-usd")); err == nil {
			status.Updated = info.ModTime().UTC().Format(time.RFC3339)
		}
		floor := new(big.Rat).Mul(peak, big.NewRat(int64(10000-limit), 10000))
		text := floor.FloatString(2)
		status.Floor = &text
		if equity.Cmp(peak) < 0 {
			loss := new(big.Rat).Quo(new(big.Rat).Sub(peak, equity), peak)
			status.Drawdown = loss.Mul(loss, big.NewRat(10000, 1)).FloatString(1)
			status.Suspended = equity.Cmp(floor) <= 0
		}
		return enc.Encode(status)
	}
	plan := riskRebase{Account: account, Previous: previous, Peak: raw}
	if !confirm {
		if err := enc.Encode(plan); err != nil {
			return err
		}
		return errors.New("rebase replaces the drawdown baseline; rerun with -confirm")
	}
	unlock, err := riskstate.Lock(dir)
	if err != nil {
		return fmt.Errorf("drawdown state busy: %w", err)
	}
	defer unlock()
	if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err = riskstate.WritePeak(dir, raw); err != nil {
		return err
	}
	rec := riskstate.Rebase{At: now.UTC().Format(time.RFC3339), Environment: environment(demo), Account: account, Previous: previous, Peak: raw}
	if err = riskstate.Journal(root, rec); err != nil {
		return fmt.Errorf("peak replaced but journal failed: %w", err)
	}
	plan.Applied, plan.Journal = true, filepath.Join(root, "rebase.jsonl")
	return enc.Encode(plan)
}

func environment(demo bool) string {
	if demo {
		return "demo"
	}
	return "live"
}
