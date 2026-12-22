package main

import (
	"bufio"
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
	"okx-mcp/internal/okx"
)

// journalReader reads the account for the journal: signed GET requests only.
type journalReader interface {
	journal.Reader
	AccountConfig(context.Context) (okx.AccountConfig, error)
}

// journalClient builds the read-only account client; tests replace it.
var journalClient = func(configDir string, demo bool) (journalReader, error) {
	client, _, err := accountClientIn(configDir, demo)
	return client, err
}

type labelLine struct {
	OrderID string `json:"order_id"`
	Tag     string `json:"tag"`
	Closes  string `json:"closes"`
	Note    string `json:"note"`
}

type labelReport struct {
	Labels  int      `json:"labels"`
	Removed int      `json:"removed"`
	Known   int      `json:"known_orders" jsonschema:"labelled orders already in the journal; the others apply once a sync reads them"`
	Unknown []string `json:"not_yet_in_journal,omitempty"`
}

// readLabels parses JSON lines of order_id, tag, closes and note.
func readLabels(r io.Reader, now time.Time) ([]datastore.Label, error) {
	var out []datastore.Label
	seen := map[string]bool{}
	lines := bufio.NewScanner(r)
	for n := 1; lines.Scan(); n++ {
		text := strings.TrimSpace(lines.Text())
		if text == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(text))
		dec.DisallowUnknownFields()
		var l labelLine
		if err := dec.Decode(&l); err != nil {
			return nil, fmt.Errorf("line %d: %w", n, err)
		}
		l.OrderID, l.Closes = strings.TrimSpace(l.OrderID), strings.TrimSpace(l.Closes)
		tag, _, err := journal.ParseTag(l.Tag)
		switch {
		case err != nil:
			return nil, fmt.Errorf("line %d: %w", n, err)
		case !journal.ValidOrderID(l.OrderID):
			return nil, fmt.Errorf("line %d: order_id must be an OKX order or algo ID", n)
		case l.Closes != "" && !journal.ValidOrderID(l.Closes):
			return nil, fmt.Errorf("line %d: closes must be the OKX order ID of the sale", n)
		case l.Closes == l.OrderID && l.Closes != "":
			return nil, fmt.Errorf("line %d: an order cannot close itself", n)
		case len(l.Note) > 200:
			return nil, fmt.Errorf("line %d: note is limited to 200 characters", n)
		case seen[l.OrderID]:
			return nil, fmt.Errorf("line %d: order %s is labelled twice", n, l.OrderID)
		}
		seen[l.OrderID] = true
		out = append(out, datastore.Label{OrderID: l.OrderID, Tag: tag, Closes: l.Closes, Note: l.Note, AtMS: now.UnixMilli()})
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("no label in the input")
	}
	return out, nil
}

func runJournal(args []string) error {
	action := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("journal", flag.ContinueOnError)
	configDir := configDirFlag(fs)
	dataDir := dataDirFlag(fs)
	demo := demoFlag(fs)
	tag := fs.String("tag", "", "show: exact tag, or a prefix ending in * such as T-ARB-*")
	strategy := fs.String("strategy", "", "show, pnl: tag prefix before the first dash, such as T, or untagged")
	instrument := fs.String("instrument", "", "show: one instrument, such as ARB-USDT")
	state := fs.String("state", "", "show: open, closed or an exact state such as filled")
	since := fs.String("since", "", "show: created from; pnl: realized from (YYYY-MM-DD or RFC 3339, UTC)")
	until := fs.String("until", "", "show, pnl: before this time (YYYY-MM-DD or RFC 3339, UTC)")
	limit := fs.Int("limit", 50, "show: orders listed, newest first, 1..5000")
	detail := fs.Bool("detail", false, "show: events and fills of each order; pnl: each sell-first round trip")
	offline := fs.Bool("offline", false, "show, pnl: read the journal as stored, without contacting OKX")
	file := fs.String("file", "", "label: JSON lines of order_id, tag, closes and note, or - for stdin")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	switch action {
	case "show", "sync", "pnl", "label":
	default:
		return errors.New("unknown journal action, see help journal")
	}
	if *offline && action != "show" && action != "pnl" {
		return errors.New("-offline applies to show and pnl")
	}
	if (*file != "") != (action == "label") {
		return errors.New("label needs -file, and only label takes it")
	}
	if *limit < 1 || *limit > 5000 {
		return errors.New("-limit must be 1 to 5000")
	}
	var labels []datastore.Label
	if action == "label" {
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
		if labels, err = readLabels(in, time.Now()); err != nil {
			return err
		}
	}
	from, to, err := cliWindow(*since, *until)
	if err != nil {
		return err
	}
	paths, err := settings(*configDir)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	store, err := datastore.Open(ctx, *dataDir, *demo, !*offline)
	if err != nil {
		return err
	}
	defer store.Close()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")

	var account, uid string
	var reader journalReader
	if *offline {
		accounts, err := store.JournalAccounts(ctx)
		if err != nil {
			return err
		}
		if len(accounts) != 1 {
			return fmt.Errorf("the journal holds %d accounts for this environment: run without -offline to select the key's account", len(accounts))
		}
		account = accounts[0]
	} else if reader, uid, err = readAccount(ctx, *configDir, *demo); err != nil {
		return err
	} else {
		account = journal.Account(*demo, uid)
	}

	var report *journal.SyncReport
	if action != "label" && !*offline {
		closes, err := journal.ReadClosesLedger(journal.ClosesLedger(paths.Risk, *demo, uid))
		if err != nil {
			return err
		}
		r, err := journal.Sync(ctx, store, reader, journal.SyncOptions{Account: account, Closes: closes, Now: dataNow, Pause: pauseFor(pageGap)})
		if err != nil {
			return fmt.Errorf("journal sync: %w", err)
		}
		report = &r
	}
	switch action {
	case "sync":
		return enc.Encode(report)
	case "label":
		if _, err := store.PutLabels(ctx, account, labels); err != nil {
			return err
		}
		orders, err := store.JournalOrders(ctx, account, 0, 0)
		if err != nil {
			return err
		}
		known := map[string]bool{}
		for _, o := range orders {
			known[o.OrderID] = o.OrderID != ""
		}
		out := labelReport{}
		for _, l := range labels {
			if l.Tag == "" && l.Closes == "" {
				out.Removed++
				continue
			}
			out.Labels++
			if known[l.OrderID] {
				out.Known++
			} else {
				out.Unknown = append(out.Unknown, l.OrderID)
			}
		}
		return enc.Encode(out)
	case "pnl":
		results, err := journal.Results(ctx, store, account, journal.PnLOptions{From: from, To: to, Strategy: *strategy, Detail: *detail})
		if err != nil {
			return err
		}
		return enc.Encode(struct {
			Sync       *journal.SyncReport      `json:"sync,omitempty"`
			Strategies []journal.StrategyResult `json:"strategies"`
		}{report, append([]journal.StrategyResult{}, results...)})
	}
	orders, total, err := journal.Select(ctx, store, account, journal.Filter{Tag: *tag, Strategy: *strategy, Instrument: strings.ToUpper(*instrument),
		State: strings.ToLower(*state), From: from, To: to, Limit: *limit}, *detail)
	if err != nil {
		return err
	}
	return enc.Encode(struct {
		Sync   *journal.SyncReport `json:"sync,omitempty"`
		Total  int                 `json:"total"`
		Orders []journal.OrderView `json:"orders"`
	}{report, total, append([]journal.OrderView{}, orders...)})
}

// readAccount opens the read-only account client after checking that the
// key cannot trade, withdraw or transfer, and returns the account UID.
func readAccount(ctx context.Context, configDir string, demo bool) (journalReader, string, error) {
	reader, err := journalClient(configDir, demo)
	if err != nil {
		return nil, "", err
	}
	cfg, err := reader.AccountConfig(ctx)
	if err != nil {
		return nil, "", fmt.Errorf("permission check: %w", err)
	}
	if perms := okx.EvaluatePermissions(cfg, true, demo); !perms.Accepted {
		return nil, "", fmt.Errorf("refusing to read account data: %s", perms.Summary)
	}
	if cfg.UID == "" {
		return nil, "", errors.New("account UID unavailable")
	}
	return reader, cfg.UID, nil
}

// cliWindow parses -since and -until as UTC days or RFC 3339 times.
func cliWindow(since, until string) (int64, int64, error) {
	parse := func(name, s string) (int64, error) {
		if s = strings.TrimSpace(s); s == "" {
			return 0, nil
		}
		if t, err := time.Parse(time.DateOnly, s); err == nil {
			return t.UnixMilli(), nil
		}
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return 0, fmt.Errorf("-%s: use YYYY-MM-DD or an RFC 3339 time", name)
		}
		return t.UnixMilli(), nil
	}
	from, err := parse("since", since)
	if err != nil {
		return 0, 0, err
	}
	to, err := parse("until", until)
	if err != nil {
		return 0, 0, err
	}
	if to != 0 && to <= from {
		return 0, 0, errors.New("-until must be after -since")
	}
	return from, to, nil
}
