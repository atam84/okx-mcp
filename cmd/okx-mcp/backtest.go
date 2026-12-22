package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"okx-mcp/internal/dashboard"
	"okx-mcp/internal/simulation"
)

func runBacktest(args []string) error {
	if len(args) > 0 && args[0] == "ladder" {
		return runBacktestLadder(args[1:])
	}
	fs := flag.NewFlagSet("backtest", flag.ContinueOnError)
	html := fs.String("dashboard", "", "write a new standalone local HTML report")
	input := fs.String("input", "", "offline JSON scenario, or - for stdin")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *input == "" {
		return fmt.Errorf("backtest requires -input FILE or -input -")
	}
	f := os.Stdin
	if *input != "-" {
		var err error
		f, err = os.Open(*input)
		if err != nil {
			return err
		}
		defer f.Close()
	}
	in, err := simulation.DecodeBacktest(f)
	if err != nil {
		return err
	}
	r, err := simulation.RunBacktest(in)
	if err != nil {
		return err
	}
	if *html != "" {
		if err := dashboard.Write(*html, r); err != nil {
			return err
		}
	}
	return json.NewEncoder(os.Stdout).Encode(r)
}
