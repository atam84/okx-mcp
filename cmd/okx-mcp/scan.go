package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"okx-mcp/internal/mcpserver"
	"okx-mcp/internal/okx"
)

func runScan(args []string) error {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	pairs := fs.String("pairs", "", "comma-separated Spot USDT pairs")
	interval := fs.Duration("interval", time.Minute, "delay after each scan, at least 5s")
	count := fs.Int("count", 0, "number of scans, 0 until interrupted")
	var input mcpserver.LiquidityInput
	fs.StringVar(&input.SizeUSDT, "size-usdt", "500", "target size in USDT")
	fs.StringVar(&input.MinVolume24hUSDT, "min-volume-usdt", "50000000", "minimum 24h turnover in USDT")
	fs.StringVar(&input.MaxSpreadBps, "max-spread-bps", "2", "maximum bid/ask spread in basis points")
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	input.Pairs = strings.Split(*pairs, ",")
	client, err := okx.NewProductionClient(okx.Options{Demo: *demo})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	encoder := json.NewEncoder(os.Stdout)
	err = mcpserver.WatchLiquidity(ctx, client, input, *interval, *count, func(e mcpserver.LiquidityEvent) error { return encoder.Encode(e) })
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
