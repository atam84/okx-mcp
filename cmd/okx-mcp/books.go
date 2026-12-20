package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"okx-mcp/internal/orderbook"
)

// runBooks never loads account credentials, even for the demo feed.
func runBooks(args []string) error {
	fs := flag.NewFlagSet("books", flag.ContinueOnError)
	pair := fs.String("instrument", "", "Spot USDT pair, e.g. BTC-USDT")
	depth := fs.Int("depth", 10, "levels per side, 1 to 400")
	updates := fs.Int("updates", -1, "increments after snapshot, 0 for snapshot only, -1 to stream continuously")
	save := fs.String("record", "", "save validated channel events to a new JSONL file")
	replay := fs.String("replay", "", "read a recorded JSONL file without network access")
	size := fs.String("analyze-usdt", "", "summarize a replay at this USDT size using all available levels")
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	id, err := orderbook.NormalizePair(*pair)
	if err != nil {
		return err
	}
	if *depth < 1 || *depth > orderbook.MaxDepth || *updates < -1 {
		return fmt.Errorf("depth must be 1 to 400 and updates at least -1")
	}
	if *save != "" && *replay != "" {
		return errors.New("choose either -record or -replay")
	}
	if *size != "" && *replay == "" {
		return errors.New("-analyze-usdt requires -replay")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stream := orderbook.Stream{Instrument: id, Depth: *depth, Demo: *demo, Updates: *updates}
	stream.OnReconnect = func(err error) {
		fmt.Fprintf(os.Stderr, "books %s unavailable, waiting for a fresh snapshot: %v\n", id, err)
	}
	encoder := json.NewEncoder(os.Stdout)
	emit := func(v orderbook.View) error { return encoder.Encode(v) }
	if *replay != "" {
		var file *os.File
		file, err = os.Open(*replay)
		if err != nil {
			return err
		}
		defer file.Close()
		if *size != "" {
			analyzer, err := orderbook.NewAnalyzer(*size, "", "")
			if err != nil {
				return err
			}
			stream.Depth = orderbook.MaxDepth
			if err := stream.Replay(ctx, file, analyzer.Observe); err != nil {
				return err
			}
			result, err := analyzer.Result()
			if err != nil {
				return err
			}
			return encoder.Encode(result)
		}
		err = stream.Replay(ctx, file, emit)
	} else {
		var file *os.File
		if *save != "" {
			file, err = os.OpenFile(*save, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if err != nil {
				return err
			}
			stream.Record = file
		}
		err = stream.Watch(ctx, emit)
		if file != nil {
			if closeErr := file.Close(); closeErr != nil {
				return closeErr
			}
		}
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}
