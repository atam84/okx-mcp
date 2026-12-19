package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"okx-mcp/internal/alerts"
	"okx-mcp/internal/localdata"
	"okx-mcp/internal/okx"
)

func runAlerts(args []string) error {
	fs := flag.NewFlagSet("alerts", flag.ContinueOnError)
	file := fs.String("rules", "", "price rules JSON array")
	state := fs.String("state", "", "private alert state")
	replay := fs.String("replay", "", "offline ticks JSON array")
	interval := fs.Duration("interval", time.Minute, "poll interval, at least 5s")
	count := fs.Int("count", 0, "number of polls, 0 until interrupted")
	bell := fs.Bool("bell", false, "ring the local terminal on crossings")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *file == "" || *state == "" || *count < 0 || *interval < 5*time.Second {
		return fmt.Errorf("require rules, state, count >= 0 and interval >= 5s")
	}
	var rules []alerts.Rule
	if err := localdata.Read(*file, &rules); err != nil {
		return err
	}
	pairs, err := alerts.Pairs(rules)
	if err != nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	process := func(ticks []alerts.Tick) error {
		events, err := alerts.Process(*state, rules, ticks)
		if err != nil {
			return err
		}
		for _, e := range events {
			if err = out.Encode(e); err != nil {
				return err
			}
			if *bell {
				fmt.Fprint(os.Stderr, "\a")
			}
		}
		return nil
	}
	if *replay != "" {
		var ticks []alerts.Tick
		if err = localdata.Read(*replay, &ticks); err != nil {
			return err
		}
		return process(ticks)
	}
	c, err := okx.NewProductionClient(okx.Options{})
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	for i := 0; *count == 0 || i < *count; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(*interval):
			}
		}
		rows, err := c.Tickers(ctx, okx.InstSpot)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		ticks, err := alertTicks(pairs, rows, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		if err = process(ticks); err != nil {
			return err
		}
	}
	return nil
}
func alertTicks(pairs []string, rows []okx.Ticker, now int64) ([]alerts.Tick, error) {
	byID := map[string]okx.Ticker{}
	for _, t := range rows {
		byID[t.InstID] = t
	}
	var ticks []alerts.Tick
	for _, id := range pairs {
		t := byID[id]
		q, err := spotQuote(t, id, now)
		if err != nil {
			return nil, err
		}
		ticks = append(ticks, alerts.Tick{Pair: id, At: q.AtMS, Price: string(t.Last)})
	}
	return ticks, nil
}
