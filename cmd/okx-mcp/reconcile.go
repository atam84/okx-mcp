package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
)

// readExpected parses a JSON array of expected orders, or one object per
// line.
func readExpected(r io.Reader) ([]datastore.JournalOrder, error) {
	data, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return nil, err
	}
	var list []journal.Expected
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '[' {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&list); err != nil {
			return nil, fmt.Errorf("expected orders: %w", err)
		}
	} else {
		lines := bufio.NewScanner(bytes.NewReader(data))
		for n := 1; lines.Scan(); n++ {
			text := strings.TrimSpace(lines.Text())
			if text == "" {
				continue
			}
			dec := json.NewDecoder(strings.NewReader(text))
			dec.DisallowUnknownFields()
			var e journal.Expected
			if err := dec.Decode(&e); err != nil {
				return nil, fmt.Errorf("line %d: %w", n, err)
			}
			list = append(list, e)
		}
		if err := lines.Err(); err != nil {
			return nil, err
		}
	}
	out, err := journal.ParseExpected(list)
	if err == nil && out == nil {
		out = []datastore.JournalOrder{} // an empty list expects nothing open
	}
	return out, err
}

func runReconcile(args []string) error {
	fs := flag.NewFlagSet("reconcile", flag.ContinueOnError)
	configDir := configDirFlag(fs)
	dataDir := dataDirFlag(fs)
	demo := demoFlag(fs)
	file := fs.String("file", "", "orders expected open: a JSON array or one object per line, or - for stdin; default: the journal's open orders")
	fillsSince := fs.String("fills-since", "", "check OKX fills since this time against the journal (YYYY-MM-DD or RFC 3339, UTC); default 7 days ago")
	fix := fs.Bool("fix-journal", false, "after comparing, update the local journal from OKX; the account never changes")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("reconcile takes no argument, see help reconcile")
	}
	var expected []datastore.JournalOrder
	if *file != "" {
		in := io.Reader(os.Stdin)
		if *file != "-" {
			f, err := os.Open(*file)
			if err != nil {
				return err
			}
			defer f.Close()
			in = f
		}
		var err error
		if expected, err = readExpected(in); err != nil {
			return err
		}
	}
	from, _, err := cliWindow(*fillsSince, "")
	if err != nil {
		return err
	}
	var since time.Time
	if from != 0 {
		since = time.UnixMilli(from)
	}
	paths, err := settings(*configDir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	reader, uid, err := readAccount(ctx, *configDir, *demo)
	if err != nil {
		return err
	}
	store, err := datastore.Open(ctx, *dataDir, *demo, true)
	if err != nil {
		return err
	}
	defer store.Close()
	account := journal.Account(*demo, uid)
	report, err := journal.Reconcile(ctx, store, reader, journal.ReconcileOptions{Account: account, Expected: expected,
		FillsSince: since, Now: dataNow, Pause: pauseFor(pageGap)})
	if err != nil {
		return fmt.Errorf("reconcile: %w", err)
	}
	out := struct {
		AsOf string `json:"as_of"`
		journal.ReconcileReport
		JournalFix *journal.SyncReport `json:"journal_fix,omitempty"`
	}{AsOf: dataNow().UTC().Format(time.RFC3339), ReconcileReport: report}
	var fixErr error
	if *fix {
		closes, err := journal.ReadClosesLedger(journal.ClosesLedger(paths.Risk, *demo, uid))
		if err != nil {
			return err
		}
		r, err := journal.Sync(ctx, store, reader, journal.SyncOptions{Account: account, Closes: closes, Now: dataNow, Pause: pauseFor(pageGap)})
		if err != nil {
			fixErr = fmt.Errorf("journal fix: %w", err)
		} else {
			out.JournalFix = &r
		}
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	switch {
	case fixErr != nil:
		return fixErr
	case !report.InSync:
		return errors.New("open orders differ from what was expected, see the report")
	}
	return nil
}
