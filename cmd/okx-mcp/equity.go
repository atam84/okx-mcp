package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"okx-mcp/internal/dashboard"
	"okx-mcp/internal/history"
	"okx-mcp/internal/localdata"
)

func runEquity(args []string) error {
	fs := flag.NewFlagSet("equity", flag.ContinueOnError)
	file := fs.String("file", "", "local equity timeline")
	record := fs.Bool("record", false, "add one read-only Trading balance")
	input := fs.String("input", "", "offline samples or declared external flows")
	svg := fs.String("svg", "", "write a new SVG chart")
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *file == "" || *record && *input != "" {
		return fmt.Errorf("provide -file and at most one of -record or -input")
	}
	var line history.Timeline
	var err error
	switch {
	case *record:
		c, _, e := accountClient(*demo)
		if e != nil {
			return e
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		line, err = history.Record(ctx, c, *file, time.Now())
	case *input != "":
		var in history.EquityInput
		if err = localdata.Read(*input, &in); err != nil {
			return err
		}
		line, err = history.Merge(*file, "", in)
	default:
		line, err = history.LoadTimeline(*file)
	}
	if err != nil {
		return err
	}
	if *svg != "" {
		if err = dashboard.WriteChart(*svg, line); err != nil {
			return err
		}
	}
	points, err := line.Points()
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(points)
}
