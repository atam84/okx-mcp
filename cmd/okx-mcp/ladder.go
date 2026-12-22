package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"okx-mcp/internal/ladder"
	"okx-mcp/internal/simulation"
)

const ladderHelp = `Backtests a Spot tier ladder, as okx-trading's strategy T, on closed candles of the local store; the
missing ones are fetched from OKX's public market data, without a key, and stored. A core share is never
traded and the rest is split into equal tiers. A tier holding coins sells one step above the reference and
rests its buy-back one step under the sale; when nothing is sold and the price falls a step, the reference
follows it down. Each step runs over the whole window and over each half, and is compared with holding the
coin. -start-from usdt buys first, one step apart under the start price; mixed starts -coin-pct of the
tiers as coins. -buyback same_quantity buys the sold quantity back and keeps the gain in USDT. Fills are
simplified (see the assumptions in -json): a simulation on past prices, not a forecast. No order is sent.`

func runBacktestLadder(args []string) error {
	fs := flag.NewFlagSet("backtest ladder", flag.ContinueOnError)
	dir := dataDirFlag(fs)
	demo := demoFlag(fs)
	inst := fs.String("instrument", "", "Spot USDT pair, such as OP-USDT")
	frame := fs.String("timeframe", "5m", "5m or 1h")
	days := fs.Int("days", ladder.DefaultDays, "days of history, 7 to 365")
	asOf := fs.String("as-of", "", "RFC 3339 end of the window (default now)")
	offline := fs.Bool("offline", false, "only read the local store, no exchange calls")
	steps := fs.String("steps", "1.5,2,3", "grid steps in percent, separated by commas, at most 6")
	capital := fs.Float64("capital-usdt", 100, "starting value in USDT")
	core := fs.Float64("core-pct", ladder.DefaultCorePct, "share of the capital kept as coins and never traded, 0 to 95")
	tiers := fs.Int("tiers", 4, "equal tiers sharing the rest, 1 to 50")
	start := fs.String("start-from", simulation.StartCoins, "coins, usdt or mixed")
	coinPct := fs.Float64("coin-pct", 50, "with -start-from mixed, the share of the tiers that start as coins")
	buyback := fs.String("buyback", simulation.BuybackAll, "all (coins grow) or same_quantity (gain kept in USDT)")
	stop := fs.Float64("stop-pct", 0, "rally stop: buy a sold tier back at market this percent above its sale; 0 for none")
	maker := fs.Float64("maker-bps", ladder.DefaultMakerBps, "maker fee in basis points, for the resting orders")
	taker := fs.Float64("taker-bps", ladder.DefaultTakerBps, "taker fee in basis points, for rally stops")
	asJSON := fs.Bool("json", false, "print the JSON report")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	req := ladder.Request{Instrument: *inst, Timeframe: *frame, Days: *days, Offline: *offline,
		Config: simulation.LadderConfig{CapitalUSDT: *capital, CorePct: *core, Tiers: *tiers, StartFrom: *start, CoinPct: *coinPct,
			Buyback: *buyback, StopPct: *stop, MakerBps: *maker, TakerBps: *taker}}
	if *inst == "" {
		return fmt.Errorf("backtest ladder requires -instrument, such as OP-USDT")
	}
	if *asOf != "" {
		at, err := time.Parse(time.RFC3339, *asOf)
		if err != nil {
			return fmt.Errorf("-as-of must be an RFC 3339 timestamp")
		}
		req.AsOf = at
	}
	for _, s := range strings.Split(*steps, ",") {
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return fmt.Errorf("-steps must be percentages separated by commas, such as 1.5,2,3")
		}
		req.Steps = append(req.Steps, v)
	}
	sup, done, err := pluginSupplier(*dir, "", *demo)
	if err != nil {
		return err
	}
	defer done()
	r, err := ladder.Backtest(context.Background(), sup, req)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	printLadder(os.Stdout, r)
	return nil
}

func printLadder(w io.Writer, r ladder.Report) {
	c := r.Config
	stop := "none"
	if c.StopPct > 0 {
		stop = fmt.Sprintf("%g%%", c.StopPct)
	}
	start := c.StartFrom
	if c.StartFrom == simulation.StartMixed {
		start = fmt.Sprintf("mixed (%g%% coins)", c.CoinPct)
	}
	fmt.Fprintf(w, "%s %s, %s to %s: %d candles, %d missing, %d fetched\n", r.Instrument, r.Timeframe, r.From, r.To, r.Candles, r.Missing, r.Fetched)
	if r.FetchNote != "" {
		fmt.Fprintf(w, "note: %s\n", r.FetchNote)
	}
	fmt.Fprintf(w, "%g USDT, core %g%%, %d tiers, start %s, buy-back %s, rally stop %s, fees %g/%g bps\n\n",
		c.CapitalUSDT, c.CorePct, c.Tiers, start, c.Buyback, stop, c.MakerBps, c.TakerBps)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "step\tresult\tvs hold\t1st half vs hold\t2nd half vs hold\ttrips/day\tavg/trip\tcoins\tstops\twaiting\t")
	for _, run := range r.Runs {
		f := run.Full
		fmt.Fprintf(tw, "%g%%\t%+.2f\t%+.2f\t%+.2f\t%+.2f\t%.2f\t%.3f\t%+.1f%%\t%d\t%d\t\n", run.StepPct, f.ResultUSDT, f.VsHoldUSDT,
			run.FirstHalf.VsHoldUSDT, run.SecondHalf.VsHoldUSDT, f.TripsPerDay, f.AvgGainPerTrip, f.CoinsChangePct, f.Stops, f.WaitingBuys)
	}
	tw.Flush()
	if len(r.Runs) > 0 {
		h := r.Runs[0]
		fmt.Fprintf(w, "\nHolding the coin: %+.2f USDT (first half %+.2f, second half %+.2f). Results in USDT.\n",
			h.Full.HoldResultUSDT, h.FirstHalf.HoldResultUSDT, h.SecondHalf.HoldResultUSDT)
	}
	fmt.Fprintln(w, "A simulation on past prices with simplified fills, not a forecast.")
}
