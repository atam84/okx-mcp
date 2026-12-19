package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"okx-mcp/internal/simulation"
)

func runPaper(args []string) error {
	fs := flag.NewFlagSet("paper", flag.ContinueOnError)
	dir := fs.String("journal", "", "dedicated local directory for the fictional portfolio")
	input := fs.String("input", "", "JSON batch file or - for stdin, omit to replay without writes")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *dir == "" {
		return fmt.Errorf("paper requires -journal DIR")
	}
	var batch *simulation.Batch
	if *input != "" {
		f := os.Stdin
		if *input != "-" {
			var err error
			f, err = os.Open(*input)
			if err != nil {
				return err
			}
			defer f.Close()
		}
		b, err := simulation.DecodeBatch(f)
		if err != nil {
			return err
		}
		batch = &b
	}
	report, err := simulation.Paper(*dir, batch)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}
