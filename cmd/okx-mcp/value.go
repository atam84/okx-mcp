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
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/worth"
)

// valueReader reads what the value history needs: signed GET requests and
// public prices only.
type valueReader interface {
	AccountConfig(context.Context) (okx.AccountConfig, error)
	worth.PortfolioReader
	worth.FlowReader
	worth.CandleReader
}

// valueClient builds the read-only account client; tests replace it.
var valueClient = func(configDir string, demo bool) (valueReader, error) {
	client, _, err := accountClientIn(configDir, demo)
	return client, err
}

type valueCollect struct {
	Recorded  bool                `json:"snapshot_recorded"`
	Snapshot  string              `json:"snapshot_value_usdt,omitempty"`
	Detection *worth.DetectReport `json:"detection,omitempty"`
}

func runValue(args []string) error {
	action := "report"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("value", flag.ContinueOnError)
	configDir := configDirFlag(fs)
	dataDir := dataDirFlag(fs)
	demo := demoFlag(fs)
	by := fs.String("by", "day", "report: day or month")
	since := fs.String("since", "", "report: first period (YYYY-MM-DD or RFC 3339, UTC)")
	until := fs.String("until", "", "report: before this time (YYYY-MM-DD or RFC 3339, UTC)")
	limit := fs.Int("limit", 0, "report: latest periods shown, default 31 days or 24 months, 1..400")
	offline := fs.Bool("offline", false, "report: from the stored history, without reading the account")
	file := fs.String("file", "", "import: JSON file with baseline, deposits, withdrawals and snapshots (the shape of state.json), or - for stdin")
	accept := fs.Bool("accept", false, "flows: count detected deposits and withdrawals automatically from -from on (command line only)")
	from := fs.String("from", "", "flows -accept: time detected flows start to count (YYYY-MM-DD or RFC 3339); default now")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	switch action {
	case "report", "record", "flows", "import":
	default:
		return errors.New("unknown value action, see help value")
	}
	if fs.NArg() > 0 {
		return errors.New("value takes no argument after its action, see help value")
	}
	if *offline && action != "report" {
		return errors.New("-offline applies to report")
	}
	if (*file != "") != (action == "import") {
		return errors.New("import needs -file, and only import takes it")
	}
	if *accept && action != "flows" || *from != "" && !*accept {
		return errors.New("-accept applies to flows, and -from to flows -accept")
	}
	*by = strings.ToLower(*by)
	if *by != "day" && *by != "month" {
		return errors.New("-by must be day or month")
	}
	if *limit == 0 {
		*limit = map[string]int{"day": 31, "month": 24}[*by]
	}
	if *limit < 1 || *limit > 400 {
		return errors.New("-limit must be 1 to 400")
	}
	start, end, err := cliWindow(*since, *until)
	if err != nil {
		return err
	}
	acceptFrom := dataNow()
	if *from != "" {
		ms, _, err := cliWindow(*from, "")
		if err != nil {
			return errors.New("-from: use YYYY-MM-DD or an RFC 3339 time")
		}
		if acceptFrom = time.UnixMilli(ms); acceptFrom.After(dataNow()) {
			return errors.New("-from cannot be in the future")
		}
	}
	var imported worth.Imported
	if action == "import" {
		in := io.Reader(os.Stdin)
		if *file != "-" {
			f, err := os.Open(*file)
			if err != nil {
				return err
			}
			defer f.Close()
			in = f
		}
		if imported, err = worth.ReadImport(in); err != nil {
			return err
		}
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

	var account string
	var reader valueReader
	if *offline {
		accounts, err := store.EquityAccounts(ctx)
		if err != nil {
			return err
		}
		if len(accounts) != 1 {
			return fmt.Errorf("the value history holds %d accounts for this environment: run without -offline to select the key's account", len(accounts))
		}
		account = accounts[0]
	} else {
		if reader, err = valueClient(*configDir, *demo); err != nil {
			return err
		}
		cfg, err := reader.AccountConfig(ctx)
		if err != nil {
			return fmt.Errorf("permission check: %w", err)
		}
		if perms := okx.EvaluatePermissions(cfg, true, *demo); !perms.Accepted {
			return fmt.Errorf("refusing to read account data: %s", perms.Summary)
		}
		if cfg.UID == "" {
			return errors.New("account UID unavailable")
		}
		account = journal.Account(*demo, cfg.UID)
	}

	if action == "import" {
		out := struct {
			Baseline  bool `json:"baseline_replaced"`
			Flows     int  `json:"declared_flows_added"`
			Snapshots int  `json:"snapshots"`
		}{Snapshots: len(imported.Snapshots)}
		if imported.Baseline != nil {
			imported.Baseline.SetMS = dataNow().UnixMilli()
			if err := store.PutEquityBaseline(ctx, account, *imported.Baseline); err != nil {
				return err
			}
			out.Baseline = true
		}
		if out.Flows, _, err = store.PutCashFlows(ctx, account, imported.Flows); err != nil {
			return err
		}
		if err := store.PutEquitySnapshots(ctx, account, imported.Snapshots); err != nil {
			return err
		}
		return enc.Encode(out)
	}

	var collect *valueCollect
	if !*offline {
		collect = &valueCollect{}
		if action != "flows" {
			p, graph, err := worth.LoadPortfolio(ctx, reader, dataNow())
			if err != nil {
				return err
			}
			if collect.Recorded, err = worth.Record(ctx, store, account, p, graph, dataNow()); err != nil {
				return err
			}
			if collect.Recorded {
				collect.Snapshot = p.TotalEstimatedUSDT
			}
		}
		since, err := worth.DetectSince(ctx, store, account, dataNow())
		if err != nil {
			return err
		}
		r, err := worth.Detect(ctx, store, reader, worth.DetectOptions{Account: account, Since: since, Price: worth.CandlePrice(reader), Pause: pauseFor(pageGap)})
		if err != nil {
			return fmt.Errorf("deposit and withdrawal histories: %w", err)
		}
		collect.Detection = &r
	}
	switch action {
	case "record":
		return enc.Encode(collect)
	case "flows":
		if *accept {
			if err := worth.Accept(ctx, store, account, acceptFrom); err != nil {
				return err
			}
		}
		s, err := worth.Load(ctx, store, account)
		if err != nil {
			return err
		}
		if !s.HasBaseline {
			return worth.ErrEmpty
		}
		_, check := worth.Effective(s.Flows, s.Baseline.TsMS, s.AcceptedFrom)
		return enc.Encode(struct {
			Detection *worth.DetectReport `json:"detection,omitempty"`
			Baseline  string              `json:"baseline"`
			worth.FlowCheck
		}{collect.Detection, time.UnixMilli(s.Baseline.TsMS).UTC().Format(time.RFC3339), check})
	}
	report, err := worth.Assemble(ctx, store, account, worth.Options{By: *by, From: start, To: end, Limit: *limit})
	if err != nil {
		return err
	}
	return enc.Encode(struct {
		*valueCollect
		worth.Report
	}{collect, report})
}
