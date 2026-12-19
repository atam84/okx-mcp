package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"okx-mcp/internal/history"
)

func runArchive(args []string) error {
	fs := flag.NewFlagSet("archive", flag.ContinueOnError)
	file := fs.String("file", "", "private archive JSON file")
	show := fs.Bool("show", false, "read the local archive without a key")
	market := fs.String("market", "SPOT", "SPOT, MARGIN, SWAP, FUTURES or OPTION")
	start := fs.String("since", "", "initial UTC date, YYYY-MM-DD")
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *file == "" {
		return fmt.Errorf("archive requires -file")
	}
	out := json.NewEncoder(os.Stdout)
	if *show {
		a, err := history.LoadArchive(*file)
		if err != nil {
			return err
		}
		return out.Encode(a)
	}
	var since time.Time
	if *start != "" {
		var err error
		since, err = time.Parse(time.DateOnly, *start)
		if err != nil {
			return err
		}
	}
	c, _, err := accountClient(*demo)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	info, err := history.Sync(ctx, c, *file, strings.ToUpper(*market), since, time.Now())
	if err != nil {
		return err
	}
	return out.Encode(info)
}
