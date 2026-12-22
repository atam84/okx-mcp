package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/daemon"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/localdata"
	"okx-mcp/internal/okx"
)

// publicFetcher reads public candles and tickers, without a key; tests
// replace it.
var publicFetcher = func(demo bool) (daemon.Market, error) {
	return okx.NewProductionClient(okx.Options{Demo: demo})
}

// dataNow is the clock of the data and daemon commands; tests replace it.
var dataNow = time.Now

const pageGap = 220 * time.Millisecond

func pauseFor(d time.Duration) func(context.Context) error {
	return func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(d):
			return nil
		}
	}
}

type dataStats struct {
	Environment string                    `json:"environment"`
	Path        string                    `json:"path"`
	Schema      int                       `json:"schema"`
	SizeBytes   int64                     `json:"size_bytes"`
	Series      []datastore.Series        `json:"candle_series"`
	Tickers     datastore.TickerStats     `json:"ticker_snapshots"`
	Conflicts   int                       `json:"candle_conflicts"`
	Skipped     map[string][]string       `json:"legacy_files_skipped,omitempty"`
	Journal     datastore.JournalCounts   `json:"order_journal"`
	Equity      datastore.EquityCounts    `json:"value_history"`
	Watch       datastore.WatchCounts     `json:"watch"`
	Indicators  datastore.IndicatorCounts `json:"indicators"`
	Daemon      *daemonState              `json:"daemon,omitempty"`
}

type dataVerify struct {
	OK        bool                 `json:"ok"`
	Integrity []string             `json:"integrity_errors"`
	Gaps      []datastore.Gap      `json:"gaps"`
	Conflicts []datastore.Conflict `json:"conflicts"`
	Total     int                  `json:"conflicts_total"`
	Skipped   map[string][]string  `json:"legacy_files_skipped,omitempty" jsonschema:"informational: the candles of these files can be fetched again"`
}

type backfillResult struct {
	Instrument string    `json:"instrument"`
	Timeframe  string    `json:"timeframe"`
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Fetched    int       `json:"fetched_candles"`
	Missing    int64     `json:"missing_slots" jsonschema:"slots of the window still absent, often before the pair was listed"`
}

func runData(args []string) error {
	action := "stats"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("data", flag.ContinueOnError)
	dir := dataDirFlag(fs)
	demo := demoFlag(fs)
	instrument := fs.String("instrument", "", "backfill: PAIR[,PAIR...]; export: one Spot USDT pair")
	frames := fs.String("timeframe", "1h", "backfill: TF[,TF...] from 1m, 5m, 1h, 4h, 1d, 1d_okx; export: one timeframe")
	days := fs.Int("days", 30, "backfill: days of closed candles to complete, 1..3650")
	since := fs.String("since", "", "export: first open time, RFC 3339 or YYYY-MM-DD (default: oldest)")
	until := fs.String("until", "", "export: open times before this, RFC 3339 or YYYY-MM-DD (default: all)")
	format := fs.String("format", "jsonl", "export: jsonl or csv")
	out := fs.String("out", "-", "export: new file (mode 0600, never overwritten) or - for stdout")
	legacy := fs.String("legacy-dir", "", "import: absolute candle cache of earlier versions (default: $OKX_CANDLES_DIR or the user cache, per environment)")
	retention := fs.String("retention", datastore.DefaultRetention.String(), "prune: TF=DAYSd or tickers=DAYSd, comma-separated; 0 keeps everything")
	limit := fs.Int("limit", 20, "verify: gaps and conflicts listed per series, 1..1000")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *limit < 1 || *limit > 1000 {
		return errors.New("-limit must be 1 to 1000")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	switch action {
	case "stats", "verify", "export":
		store, err := datastore.Open(ctx, *dir, *demo, false)
		if err != nil {
			return err
		}
		defer store.Close()
		switch action {
		case "stats":
			r, err := statsOf(ctx, store)
			if err != nil {
				return err
			}
			return enc.Encode(r)
		case "verify":
			r, err := verifyStore(ctx, store, *limit)
			if err != nil {
				return err
			}
			if err = enc.Encode(r); err == nil && !r.OK {
				err = errors.New("the data store needs attention, see the report")
			}
			return err
		}
		return exportCandles(ctx, store, *instrument, *frames, *since, *until, *format, *out)
	case "import", "backfill", "prune", "vacuum":
	default:
		return errors.New("unknown data action, see help data")
	}
	var keep datastore.Retention
	var jobs [][2]string
	var err error
	switch action {
	case "prune":
		if keep, err = datastore.ParseRetention(*retention); err != nil {
			return err
		}
	case "backfill":
		if *days < 1 || *days > 3650 {
			return errors.New("-days must be 1 to 3650")
		}
		if jobs, err = seriesList(*instrument, *frames); err != nil {
			return err
		}
	case "import":
		if *legacy == "" {
			if *legacy, err = localdata.MarketCache("candles", *demo); err != nil {
				return err
			}
		} else if !filepath.IsAbs(*legacy) {
			return errors.New("-legacy-dir must be absolute")
		}
	}
	store, err := datastore.Open(ctx, *dir, *demo, true)
	if err != nil {
		return err
	}
	defer store.Close()
	switch action {
	case "import":
		series, err := datastore.LegacySeries(*legacy)
		if err != nil {
			return err
		}
		report := struct {
			From    string             `json:"from"`
			Series  []datastore.Import `json:"series"`
			Candles int                `json:"candles"`
			Added   int                `json:"added"`
		}{From: *legacy, Series: []datastore.Import{}}
		for _, s := range series {
			r, err := store.ImportLegacySeries(ctx, *legacy, s[0], s[1], dataNow())
			if err != nil {
				return err
			}
			report.Series = append(report.Series, r)
			report.Candles += r.Candles
			report.Added += r.Added
		}
		return enc.Encode(report)
	case "backfill":
		fetcher, err := publicFetcher(*demo)
		if err != nil {
			return err
		}
		results := []backfillResult{}
		for _, job := range jobs {
			r, err := backfill(ctx, store, fetcher, job[0], job[1], *days, dataNow(), pauseFor(pageGap))
			if err != nil {
				return fmt.Errorf("%s %s: %w", job[0], job[1], err)
			}
			results = append(results, r)
		}
		return enc.Encode(results)
	case "prune":
		counts, err := store.Prune(ctx, keep, dataNow())
		if err != nil {
			return err
		}
		return enc.Encode(map[string]any{"retention": keep.String(), "deleted": counts})
	}
	before, after, err := store.Vacuum(ctx)
	if err != nil {
		return err
	}
	return enc.Encode(map[string]int64{"size_before_bytes": before, "size_after_bytes": after})
}

func seriesList(instruments, frames string) ([][2]string, error) {
	var out [][2]string
	seen := map[string]bool{}
	for _, inst := range strings.Split(instruments, ",") {
		inst = strings.ToUpper(strings.TrimSpace(inst))
		if !bars.SpotUSDT.MatchString(inst) || inst == "USDT-USDT" {
			return nil, fmt.Errorf("-instrument needs Spot USDT pairs such as BTC-USDT, got %q", inst)
		}
		for _, frame := range strings.Split(frames, ",") {
			frame = strings.ToLower(strings.TrimSpace(frame))
			if _, ok := bars.Steps[frame]; !ok {
				return nil, fmt.Errorf("unknown timeframe %q, use 1m, 5m, 1h, 4h, 1d or 1d_okx", frame)
			}
			if !seen[inst+frame] {
				seen[inst+frame] = true
				out = append(out, [2]string{inst, frame})
			}
		}
	}
	if len(out) > 200 {
		return nil, errors.New("at most 200 pair and timeframe combinations")
	}
	return out, nil
}

type countingFetcher struct {
	bars.Fetcher
	n int
}

func (c *countingFetcher) HistoryCandles(ctx context.Context, inst, bar string, after int64, limit int) ([]okx.Candle, error) {
	c.n++
	return c.Fetcher.HistoryCandles(ctx, inst, bar, after, limit)
}

// backfill completes the closed candles of the last days, newest chunk
// first, and stores them. Slots OKX does not return stay missing.
func backfill(ctx context.Context, store *datastore.Store, source bars.Fetcher, inst, frame string, days int, now time.Time, pause func(context.Context) error) (backfillResult, error) {
	ex := &countingFetcher{Fetcher: source}
	step := bars.Steps[frame]
	end := bars.LastClose(now, frame)
	slots := (time.Duration(days)*24*time.Hour + step - 1) / step
	start := end.Add(-time.Duration(slots) * step)
	r := backfillResult{Instrument: inst, Timeframe: frame, From: start.UTC(), To: end.UTC()}
	const chunk = 5000
	for hi := end; hi.After(start); {
		lo := hi.Add(-chunk * step)
		if lo.Before(start) {
			lo = start
		}
		have, err := store.Candles(ctx, inst, frame, lo.UnixMilli(), hi.UnixMilli())
		if err != nil {
			return r, err
		}
		fresh, err := bars.Fill(ctx, ex, inst, frame, lo.UnixMilli(), hi.UnixMilli(), have, chunk/300+2, pause)
		var conflict *bars.ConflictError
		if errors.As(err, &conflict) {
			if _, stored := have[conflict.Received.OpenMS]; stored {
				_ = store.RecordConflict(ctx, inst, frame, conflict.Stored, conflict.Received, "backfill", now)
			}
		}
		if err != nil {
			return r, err
		}
		if _, conflicts, err := store.PutCandles(ctx, inst, frame, fresh, "backfill", now); err != nil {
			return r, err
		} else if len(conflicts) > 0 {
			return r, &bars.ConflictError{Stored: conflicts[0].Stored, Received: conflicts[0].Received}
		}
		r.Fetched += len(fresh)
		r.Missing += int64(hi.Sub(lo)/step) - int64(len(have)+len(fresh))
		hi = lo
		if ex.n > 0 {
			ex.n = 0
			if err := pause(ctx); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

func statsOf(ctx context.Context, store *datastore.Store) (dataStats, error) {
	r := dataStats{Environment: "live", Path: store.Path(), Schema: datastore.Version()}
	if store.Demo() {
		r.Environment = "demo"
	}
	var err error
	for _, suffix := range []string{"", "-wal"} {
		if st, e := os.Stat(store.Path() + suffix); e == nil {
			r.SizeBytes += st.Size()
		}
	}
	if r.Series, err = store.AllSeries(ctx); err != nil {
		return r, err
	}
	if r.Tickers, err = store.TickerStats(ctx); err != nil {
		return r, err
	}
	if _, r.Conflicts, err = store.Conflicts(ctx, 1); err != nil {
		return r, err
	}
	if r.Skipped, err = store.SkippedLegacy(ctx); err != nil {
		return r, err
	}
	if r.Journal, err = store.JournalTotals(ctx); err != nil {
		return r, err
	}
	if r.Equity, err = store.EquityTotals(ctx); err != nil {
		return r, err
	}
	if r.Watch, err = store.WatchTotals(ctx); err != nil {
		return r, err
	}
	if r.Indicators, err = store.IndicatorTotals(ctx); err != nil {
		return r, err
	}
	r.Daemon, err = daemonStatus(ctx, store)
	return r, err
}

func verifyStore(ctx context.Context, store *datastore.Store, limit int) (dataVerify, error) {
	var r dataVerify
	var err error
	if r.Integrity, err = store.Check(ctx); err != nil {
		return r, err
	}
	if r.Integrity == nil {
		r.Integrity = []string{}
	}
	series, err := store.AllSeries(ctx)
	if err != nil {
		return r, err
	}
	r.Gaps = []datastore.Gap{}
	for _, s := range series {
		if s.Missing == 0 {
			continue
		}
		gaps, err := store.Gaps(ctx, s.Instrument, s.Timeframe, limit)
		if err != nil {
			return r, err
		}
		r.Gaps = append(r.Gaps, gaps...)
	}
	if r.Conflicts, r.Total, err = store.Conflicts(ctx, limit); err != nil {
		return r, err
	}
	if r.Skipped, err = store.SkippedLegacy(ctx); err != nil {
		return r, err
	}
	// Skipped legacy files are reported only: their candles can be fetched again.
	r.OK = len(r.Integrity) == 0 && len(r.Gaps) == 0 && r.Total == 0
	return r, nil
}

func parseDay(text string) (int64, error) {
	if t, err := time.Parse(time.RFC3339, text); err == nil {
		return t.UnixMilli(), nil
	}
	t, err := time.Parse(time.DateOnly, text)
	if err != nil {
		return 0, fmt.Errorf("invalid date %q, use RFC 3339 or YYYY-MM-DD", text)
	}
	return t.UnixMilli(), nil
}

func exportCandles(ctx context.Context, store *datastore.Store, inst, frame, since, until, format, out string) error {
	inst, frame = strings.ToUpper(strings.TrimSpace(inst)), strings.ToLower(strings.TrimSpace(frame))
	if !bars.SpotUSDT.MatchString(inst) || strings.Contains(frame, ",") {
		return errors.New("export needs one -instrument and one -timeframe")
	}
	if format != "jsonl" && format != "csv" {
		return errors.New("-format must be jsonl or csv")
	}
	from, to := int64(0), int64(1)<<62
	var err error
	if since != "" {
		if from, err = parseDay(since); err != nil {
			return err
		}
	}
	if until != "" {
		if to, err = parseDay(until); err != nil {
			return err
		}
	}
	var w io.Writer = os.Stdout
	if out != "-" && out != "" {
		f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return fmt.Errorf("export file: %w", err)
		}
		defer f.Close()
		w = f
	}
	step := bars.Steps[frame]
	if format == "csv" {
		cw := csv.NewWriter(w)
		if err := cw.Write([]string{"open_time", "close_time", "open", "high", "low", "close", "volume", "volume_usdt"}); err != nil {
			return err
		}
		err = store.EachCandle(ctx, inst, frame, from, to, func(c okx.Candle) error {
			at := time.UnixMilli(c.OpenMS).UTC()
			return cw.Write([]string{at.Format(time.RFC3339), at.Add(step).Format(time.RFC3339), c.Open, c.High, c.Low, c.Close, c.Volume, c.QuoteVolume})
		})
		if err != nil {
			return err
		}
		cw.Flush()
		return cw.Error()
	}
	enc := json.NewEncoder(w)
	return store.EachCandle(ctx, inst, frame, from, to, func(c okx.Candle) error {
		at := time.UnixMilli(c.OpenMS).UTC()
		return enc.Encode(map[string]string{"instrument": inst, "timeframe": frame, "open_time": at.Format(time.RFC3339), "close_time": at.Add(step).Format(time.RFC3339),
			"open": c.Open, "high": c.High, "low": c.Low, "close": c.Close, "volume": c.Volume, "volume_usdt": c.QuoteVolume})
	})
}
