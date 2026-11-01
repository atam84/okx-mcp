package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"

	"ro-binance-mcp/internal/buckets"
	"ro-binance-mcp/internal/portfolio"
)

const bucketsUsage = `Usage:
  ro-binance-mcp buckets show
  ro-binance-mcp buckets set [-core LIST] [-trading LIST] [-weekly-target USDT] [-restart] [-file PATH]

-core and -trading take comma-separated assets, such as BTC,ETH,BNB. A list you
pass replaces that bucket; an asset you put in one bucket leaves the other.
Put stablecoins such as USDT in -trading to count them as the trading cash.

When an asset joins the trading bucket, its current quantity and USDT price
are recorded as its opening position: trading P&L is measured from there.
-restart records a new opening for every trading asset, starting the count again.
`

func runBuckets(args []string) error {
	if len(args) == 0 {
		fmt.Print(bucketsUsage)
		return flag.ErrHelp
	}
	switch args[0] {
	case "show":
		return runBucketsShow(args[1:])
	case "set":
		return runBucketsSet(args[1:])
	case "help", "-h", "-help", "--help":
		fmt.Print(bucketsUsage)
		return nil
	}
	fmt.Print(bucketsUsage)
	return fmt.Errorf("unknown buckets command %q", args[0])
}

func bucketsPath(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	return buckets.DefaultPath()
}

func runBucketsShow(args []string) error {
	fs := flag.NewFlagSet("buckets show", flag.ContinueOnError)
	file := fs.String("file", "", "bucket file (default: $"+buckets.EnvFile+" or the user config directory)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	path, err := bucketsPath(*file)
	if err != nil {
		return err
	}
	cfg, err := buckets.Load(path)
	if errors.Is(err, buckets.ErrNotConfigured) {
		return fmt.Errorf("%w (%s); create it with `ro-binance-mcp buckets set -core ... -trading ...`", err, path)
	}
	if err != nil {
		return err
	}
	printBuckets(path, cfg)
	return nil
}

func printBuckets(path string, cfg buckets.Config) {
	fmt.Printf("File:          %s\n", path)
	fmt.Printf("Core:          %s\n", listOrNone(cfg.Core))
	fmt.Printf("Trading:       %s\n", listOrNone(cfg.Trading))
	if cfg.WeeklyTargetUSDT != "" {
		fmt.Printf("Weekly target: %s USDT\n", cfg.WeeklyTargetUSDT)
	}
	if len(cfg.Trading) > 0 {
		fmt.Println("\nTrading openings (P&L is measured from these):")
		for _, a := range cfg.Trading {
			o := cfg.Openings[a]
			fmt.Printf("  %-8s since %s  quantity %s  at %s USDT\n", a, o.Since.UTC().Format(time.RFC3339), o.Quantity, o.PriceUSDT)
		}
	}
}

func listOrNone(list []string) string {
	if len(list) == 0 {
		return "(none)"
	}
	return strings.Join(list, ", ")
}

func runBucketsSet(args []string) error {
	fs := flag.NewFlagSet("buckets set", flag.ContinueOnError)
	core := fs.String("core", "", "long-term assets, comma-separated")
	trading := fs.String("trading", "", "trading assets, comma-separated; include stablecoins for the trading cash")
	target := fs.String("weekly-target", "", "realized P&L to aim for each week, in USDT (empty string to remove)")
	restart := fs.Bool("restart", false, "record a new opening position for every trading asset")
	file := fs.String("file", "", "bucket file (default: $"+buckets.EnvFile+" or the user config directory)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if !given["core"] && !given["trading"] && !given["weekly-target"] && !*restart {
		fmt.Print(bucketsUsage)
		return errors.New("nothing to set")
	}
	path, err := bucketsPath(*file)
	if err != nil {
		return err
	}
	cfg, err := buckets.Load(path)
	if errors.Is(err, buckets.ErrNotConfigured) {
		cfg, err = buckets.Config{Core: []string{}, Trading: []string{}, Openings: map[string]buckets.Opening{}}, nil
	}
	if err != nil {
		return err
	}

	if given["core"] {
		list, err := buckets.ParseAssets(*core)
		if err != nil {
			return fmt.Errorf("-core: %w", err)
		}
		cfg.Core = list
		if !given["trading"] {
			cfg.Trading = without(cfg.Trading, list, "trading")
		}
	}
	if given["trading"] {
		list, err := buckets.ParseAssets(*trading)
		if err != nil {
			return fmt.Errorf("-trading: %w", err)
		}
		cfg.Trading = list
		if !given["core"] {
			cfg.Core = without(cfg.Core, list, "core")
		}
	}
	if given["weekly-target"] {
		cfg.WeeklyTargetUSDT = strings.TrimSpace(*target)
	}
	for a := range cfg.Openings {
		if !slices.Contains(cfg.Trading, a) {
			delete(cfg.Openings, a)
		}
	}
	var needOpening []string
	for _, a := range cfg.Trading {
		if _, ok := cfg.Openings[a]; *restart || !ok {
			needOpening = append(needOpening, a)
		}
	}
	if len(needOpening) > 0 {
		if err := recordOpenings(&cfg, needOpening); err != nil {
			return err
		}
	}
	if err := buckets.Save(path, cfg); err != nil {
		return err
	}
	fmt.Println("Saved.")
	printBuckets(path, cfg)
	return nil
}

// without removes the assets of remove from list, saying which moved.
func without(list, remove []string, from string) []string {
	out := []string{}
	for _, a := range list {
		if slices.Contains(remove, a) {
			fmt.Printf("Moved %s out of %s.\n", a, from)
			continue
		}
		out = append(out, a)
	}
	return out
}

// recordOpenings reads the account once and records each asset's quantity,
// across Spot, Funding and Simple Earn Flexible, at its current USDT price.
func recordOpenings(cfg *buckets.Config, assets []string) error {
	client, _, err := accountClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	perms, err := client.APIRestrictions(ctx)
	if err != nil {
		return fmt.Errorf("permission check: %w", err)
	}
	if !perms.ReadOnly {
		return fmt.Errorf("refusing to read account data: %s", perms.Summary)
	}
	account, err := client.SpotAccount(ctx)
	if err != nil {
		return fmt.Errorf("Spot balances: %w", err)
	}
	funding, err := client.FundingAssets(ctx)
	if err != nil {
		return fmt.Errorf("Funding balances: %w", err)
	}
	symbols, err := client.Symbols(ctx)
	if err != nil {
		return fmt.Errorf("trading pairs: %w", err)
	}
	tickers, err := client.Prices(ctx)
	if err != nil {
		return fmt.Errorf("prices: %w", err)
	}
	graph := portfolio.MakeGraph(symbols.Symbols, tickers)
	now := time.Now().UTC()
	p, err := portfolio.BuildPortfolio([]portfolio.Wallet{{Name: "spot", Balances: account.Balances}, {Name: "funding", Balances: funding}}, graph, now)
	if err != nil {
		return err
	}
	quantities := map[string]string{}
	for _, h := range p.Holdings {
		quantities[h.Asset] = h.Quantity
	}
	since := now.Truncate(time.Second)
	for _, a := range assets {
		price, _, ok := graph.QuoteRate(a)
		if !ok {
			return fmt.Errorf("%s has no USDT price on Binance, so its opening cannot be recorded", a)
		}
		qty := quantities[a]
		if qty == "" {
			qty = "0"
		}
		if n, ok := new(big.Rat).SetString(qty); !ok || n.Sign() < 0 {
			return fmt.Errorf("%s: invalid quantity %q", a, qty)
		}
		cfg.Openings[a] = buckets.Opening{Since: since, Quantity: qty, PriceUSDT: portfolio.FormatRate(price)}
	}
	return nil
}
