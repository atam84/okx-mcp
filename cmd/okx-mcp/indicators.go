package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/indicatorhistory"
	"okx-mcp/internal/indicators"
	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/okx"
)

type indicatorUpdate struct {
	Instrument string `json:"instrument"`
	Timeframe  string `json:"timeframe"`
	Computed   int    `json:"computed"`
}

// runIndicators shows, computes and exports the indicators of the stored
// candles. It needs no key.
func runIndicators(args []string) error {
	action := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("indicators", flag.ContinueOnError)
	dir := dataDirFlag(fs)
	demo := demoFlag(fs)
	instrument := fs.String("instrument", "", "Spot USDT pair; update and rebuild: PAIR[,PAIR...], default every stored one")
	frame := fs.String("timeframe", "", "5m, 1h, 4h, 1d or 1d_okx; show and export: default 1h; update and rebuild: TF[,TF...], default all")
	limit := fs.Int("limit", 24, "show: closed candles, 1 to 500")
	current := fs.Bool("current", false, "show: also give provisional values at the last traded price")
	offline := fs.Bool("offline", false, "show: only read the local store, no exchange calls")
	asJSON := fs.Bool("json", false, "show: print the JSON report")
	since := fs.String("since", "", "export: first open time, RFC 3339 or YYYY-MM-DD (default: oldest)")
	until := fs.String("until", "", "export: open times before this, RFC 3339 or YYYY-MM-DD (default: all)")
	out := fs.String("out", "-", "export: new file (mode 0600, never overwritten) or - for stdout")
	if err := parseActionFlags(fs, args, ""); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	switch action {
	case "show", "export":
		if *instrument == "" {
			return fmt.Errorf("indicators %s requires -instrument, such as SOL-USDT", action)
		}
	case "update", "rebuild":
	default:
		return errors.New("unknown indicators action, see help indicators")
	}
	store, err := datastore.Open(ctx, *dir, *demo, action != "export" && !*offline)
	if err != nil {
		return err
	}
	defer store.Close()
	switch action {
	case "show":
		return showIndicators(ctx, store, *demo, indicatorhistory.Request{Instrument: *instrument, Timeframe: *frame, Limit: *limit, Offline: *offline}, *current, *asJSON)
	case "export":
		return exportIndicators(ctx, store, *instrument, *frame, *since, *until, *out)
	}
	jobs, err := indicatorSeries(ctx, store, *instrument, *frame)
	if err != nil {
		return err
	}
	results := []indicatorUpdate{}
	for _, j := range jobs {
		var n int
		if action == "rebuild" {
			n, err = store.RebuildIndicators(ctx, j[0], j[1])
		} else {
			n, err = store.UpdateIndicators(ctx, j[0], j[1], 0, 1<<62)
		}
		if err != nil {
			return fmt.Errorf("%s %s: %w", j[0], j[1], err)
		}
		results = append(results, indicatorUpdate{j[0], j[1], n})
	}
	return encodeJSON(os.Stdout, results)
}

// indicatorSeries lists the stored series that match both filters.
func indicatorSeries(ctx context.Context, store *datastore.Store, instruments, frames string) ([][2]string, error) {
	split := func(s string, f func(string) string) []string {
		var out []string
		for _, part := range strings.Split(s, ",") {
			if part = f(strings.TrimSpace(part)); part != "" {
				out = append(out, part)
			}
		}
		return out
	}
	pairs, tfs := split(instruments, strings.ToUpper), split(frames, strings.ToLower)
	for _, tf := range tfs {
		if !slices.Contains(indicators.Frames, tf) {
			return nil, fmt.Errorf("-timeframe: no indicators for %q, use %s", tf, strings.Join(indicators.Frames, ", "))
		}
	}
	all, err := store.AllSeries(ctx)
	if err != nil {
		return nil, err
	}
	var out [][2]string
	for _, s := range all {
		if slices.Contains(indicators.Frames, s.Timeframe) && (len(pairs) == 0 || slices.Contains(pairs, s.Instrument)) && (len(tfs) == 0 || slices.Contains(tfs, s.Timeframe)) {
			out = append(out, [2]string{s.Instrument, s.Timeframe})
		}
	}
	if len(out) == 0 {
		return nil, errors.New("no stored candles match: see okx-mcp data stats and data backfill")
	}
	return out, nil
}

func showIndicators(ctx context.Context, store *datastore.Store, demo bool, req indicatorhistory.Request, current, asJSON bool) error {
	sup := marketdata.Supplier{Store: func(context.Context) (*datastore.Store, error) { return store, nil }, Now: dataNow, PageGap: pageGap}
	if current && req.Offline {
		return errors.New("-current needs the last traded price: leave -offline out")
	}
	if !req.Offline {
		m, err := publicFetcher(demo)
		if err != nil {
			return err
		}
		sup.Exchange = noInstruments{m}
		if current {
			inst := strings.ToUpper(strings.TrimSpace(req.Instrument))
			list, err := m.Tickers(ctx, okx.InstSpot)
			if err != nil {
				return err
			}
			for _, t := range list {
				if t.InstID == inst {
					req.Price, _ = strconv.ParseFloat(string(t.Last), 64)
				}
			}
			if !(req.Price > 0) {
				return fmt.Errorf("no last price for %s", inst)
			}
		}
	}
	r, err := indicatorhistory.Read(ctx, sup, req)
	if err != nil {
		return err
	}
	if asJSON {
		return encodeJSON(os.Stdout, r)
	}
	return printIndicators(os.Stdout, r)
}

func printIndicators(w io.Writer, r indicatorhistory.Report) error {
	fmt.Fprintf(w, "%s %s, last close %s\n\n", r.Instrument, r.Timeframe, r.End)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "close time\tclose\tRSI\tMACD hist\tEMA20\tEMA50\tSMA200\tBB low\tBB high\tATR\tvolume\t")
	price := func(v *float64) string {
		if v == nil {
			return "-"
		}
		return strconv.FormatFloat(*v, 'g', 6, 64)
	}
	row := func(at string, close float64, v indicators.Values) {
		volume := "-"
		if v.VolumeRatio20 != nil {
			volume = fmt.Sprintf("%.2fx", *v.VolumeRatio20)
		}
		fmt.Fprintf(tw, "%s\t%s\t%.1f\t%.4g\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t\n", at, price(&close), v.RSI14, v.MACDHistogram, price(&v.EMA20), price(&v.EMA50),
			price(v.SMA200), price(&v.BollingerLower), price(&v.BollingerUpper), price(v.ATR14), volume)
	}
	for _, x := range r.Rows {
		row(x.CloseTime[:16], x.Close, x.Values)
	}
	if r.Current != nil {
		row("in progress", r.Current.Price, r.Current.Values)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(r.Signals) > 0 {
		fmt.Fprintln(w)
		for _, s := range r.Signals {
			fmt.Fprintf(w, "%s  %s\n", s.Time[:16], s.Kind)
		}
	}
	if r.Missing > 0 {
		fmt.Fprintf(w, "\n%d candles have no 250 consecutive candles behind them: see okx-mcp data backfill\n", r.Missing)
	}
	for _, n := range r.Notes {
		fmt.Fprintln(w, "note:", n)
	}
	return nil
}

func exportIndicators(ctx context.Context, store *datastore.Store, inst, frame, since, until, out string) error {
	inst, frame = strings.ToUpper(strings.TrimSpace(inst)), strings.ToLower(strings.TrimSpace(frame))
	if frame == "" {
		frame = "1h"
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
	points, err := store.Indicators(ctx, inst, frame, from, to)
	if err != nil {
		return err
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
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"open_time", "close_time", "close", "rsi_14", "atr_14", "ema_20", "ema_50", "sma_20", "sma_50", "sma_200", "macd", "macd_signal", "macd_histogram",
		"bollinger_upper", "bollinger_lower", "volume_ratio_20"}); err != nil {
		return err
	}
	text := func(v *float64) string {
		if v == nil {
			return ""
		}
		return indicators.Text(*v)
	}
	step := bars.Steps[frame]
	for _, p := range points {
		at := time.UnixMilli(p.OpenMS).UTC()
		if err := cw.Write([]string{at.Format(time.RFC3339), at.Add(step).Format(time.RFC3339), text(&p.Close), text(&p.RSI14), text(p.ATR14), text(&p.EMA20), text(&p.EMA50),
			text(&p.SMA20), text(&p.SMA50), text(p.SMA200), text(&p.MACD), text(&p.MACDSignal), text(&p.MACDHistogram), text(&p.BollingerUpper), text(&p.BollingerLower), text(p.VolumeRatio20)}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
