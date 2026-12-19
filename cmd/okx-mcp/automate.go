package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/simulation"
)

func runAutomate(args []string) error {
	fs := flag.NewFlagSet("automate", flag.ContinueOnError)
	journal := fs.String("journal", "", "save simulation to a new private JSONL file")
	input := fs.String("input", "", "Spot simulation JSON file")
	watch := fs.Duration("watch", 0, "poll public Spot ticker instead of replay, minimum 5s")
	count := fs.Int("count", 0, "number of public samples, 1 to 10000")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	f, err := os.Open(*input)
	if err != nil {
		return err
	}
	defer f.Close()
	p, err := simulation.DecodeProgram(f)
	if err != nil {
		return err
	}
	a, err := simulation.NewAutomation(p)
	if err != nil {
		return err
	}
	if *watch == 0 {
		if *count != 0 || len(p.Quotes) < 1 || len(p.Quotes) > 10000 {
			return fmt.Errorf("replay requires 1 to 10000 quotes and no count")
		}
	} else if *watch < 5*time.Second || *count < 1 || *count > 10000 || len(p.Quotes) != 0 {
		return fmt.Errorf("watch requires interval >= 5s, count 1 to 10000 and no recorded quotes")
	}
	var dst io.Writer = os.Stdout
	if *journal != "" {
		log, err := os.OpenFile(*journal, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		defer log.Close()
		config := p
		config.Quotes = nil
		if err := json.NewEncoder(log).Encode(config); err != nil {
			return err
		}
		dst = io.MultiWriter(log, os.Stdout)
	}
	out := json.NewEncoder(dst)
	observe := func(q simulation.Quote) error {
		d, err := a.Observe(q)
		if err != nil {
			return err
		}
		return out.Encode(d)
	}
	if *watch == 0 {
		for _, q := range p.Quotes {
			if err := observe(q); err != nil {
				return err
			}
		}
	} else {
		c, err := okx.NewProductionClient(okx.Options{})
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		pair := p.Market.Asset + "-USDT"
		for i := 0; i < *count; i++ {
			if i > 0 {
				select {
				case <-ctx.Done():
					return out.Encode(a.Report())
				case <-time.After(*watch):
				}
			}
			t, err := c.Ticker(ctx, pair)
			if errors.Is(err, context.Canceled) {
				break
			}
			if err != nil {
				return err
			}
			q, err := spotQuote(t, pair, time.Now().UnixMilli())
			if err != nil {
				return err
			}
			if err := observe(q); err != nil {
				return err
			}
		}
	}
	return out.Encode(a.Report())
}

func spotQuote(t okx.Ticker, pair string, now int64) (simulation.Quote, error) {
	at, err := strconv.ParseInt(string(t.Ts), 10, 64)
	if err != nil || at < now-15000 || at > now+2000 || t.InstType != "SPOT" || t.InstID != pair {
		return simulation.Quote{}, fmt.Errorf("unexpected or stale Spot ticker")
	}
	return simulation.Quote{AtMS: at, Bid: string(t.BidPx), Ask: string(t.AskPx), BidSize: string(t.BidSz), AskSize: string(t.AskSz)}, nil
}
