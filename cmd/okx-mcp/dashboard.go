package main

import (
	"context"
	"flag"
	"fmt"
	"time"

	"okx-mcp/internal/alerts"
	"okx-mcp/internal/dashboard"
	"okx-mcp/internal/history"
	"okx-mcp/internal/localdata"
)

func runDashboard(args []string) error {
	fs := flag.NewFlagSet("dashboard", flag.ContinueOnError)
	out := fs.String("out", "", "new private standalone HTML file")
	input := fs.String("input", "", "offline account JSON")
	account := fs.Bool("account", false, "fetch one read-only portfolio and positions snapshot")
	line := fs.String("equity", "", "local equity timeline")
	state := fs.String("alerts", "", "local alert state")
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *out == "" || *account == (*input != "") {
		return fmt.Errorf("require -out and exactly one of -input or -account")
	}
	if envBool(envHideAmounts) {
		return fmt.Errorf("dashboard unavailable when amounts are hidden")
	}
	r := dashboard.Report{Environment: "Hors ligne"}
	hash := "offline"
	var err error
	if *account {
		c, _, err := accountClient(*demo)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		hash, err = history.Account(ctx, c)
		if err != nil {
			return err
		}
		r.Portfolio, _, err = readPortfolio(ctx, c)
		if err != nil {
			return err
		}
		r.Positions, err = c.Positions(ctx)
		if err != nil {
			return err
		}
		r.Environment = "Compte OKX"
		if *demo {
			r.Environment = "Compte démo"
		}
	} else if err = localdata.Read(*input, &r.Account); err != nil {
		return err
	}
	if *line != "" {
		t, err := history.LoadTimeline(*line)
		if err != nil {
			return err
		}
		if t.Account != hash {
			return fmt.Errorf("timeline belongs to a different account or environment")
		}
		r.Timeline = &t
	}
	if *state != "" {
		s, err := alerts.Load(*state)
		if err != nil {
			return err
		}
		r.Alerts = &s
	}
	return dashboard.WriteAccount(*out, r)
}
