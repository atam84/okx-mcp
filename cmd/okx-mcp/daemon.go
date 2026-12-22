package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"okx-mcp/internal/daemon"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/news/collector"
)

type daemonState struct {
	Running    bool                        `json:"running"`
	Lease      *datastore.Lease            `json:"lease,omitempty"`
	Collectors map[string]daemon.Collector `json:"collectors,omitempty"`
}

func daemonStatus(ctx context.Context, store *datastore.Store) (*daemonState, error) {
	lease, err := store.ReadLease(ctx, daemon.LeaseName)
	if err != nil {
		return nil, err
	}
	runs, err := daemon.Collectors(ctx, store)
	if err != nil || lease == nil && runs == nil {
		return nil, err
	}
	return &daemonState{Running: lease != nil && !lease.Expired(dataNow()), Lease: lease, Collectors: runs}, nil
}

// runDaemon collects public market data into the data store. It needs no
// key, sends no order and refuses to run beside another daemon on the store.
func runDaemon(args []string) error {
	action := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	dir := dataDirFlag(fs)
	demo := demoFlag(fs)
	newsDB := newsDBFlag(fs)
	instruments := fs.String("instruments", "", "Spot USDT pairs to collect, PAIR[,PAIR...]")
	frames := fs.String("timeframes", "5m,1h,4h,1d,1d_okx", "candle timeframes kept complete over their last 600 closed periods")
	tickers := fs.Bool("tickers", true, "store a ticker snapshot of each pair at every pass")
	withIndicators := fs.Bool("indicators", true, "keep the indicators of the collected candles in the store (5m and longer), see help indicators")
	interval := fs.Duration("interval", time.Minute, "time between passes, 30s to 1h")
	newsEvery := fs.Duration("news-interval", 15*time.Minute, "public news sync period, 0 to disable, at least 1m")
	source := fs.String("news-source", "okx", "news source for the sync, see news sources")
	retention := fs.String("retention", datastore.DefaultRetention.String(), "hourly pruning, TF=DAYSd or tickers=DAYSd; empty disables pruning")
	watchEvery := fs.Duration("watch-interval", 5*time.Minute, "watch list pass period (see help watch), 0 to disable, at least 1m")
	once := fs.Bool("once", false, "run one pass and exit, with an error if a collector failed (command line only)")
	pluginRoot := pluginsDirFlag(fs)
	config := configDirFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch action {
	case "status":
		store, err := datastore.Open(ctx, *dir, *demo, false)
		if err != nil {
			return err
		}
		defer store.Close()
		state, err := daemonStatus(ctx, store)
		if err != nil {
			return err
		}
		if state == nil {
			state = &daemonState{}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(state)
	case "run":
	default:
		return errors.New("unknown daemon action, use run or status")
	}
	if *interval < 30*time.Second || *interval > time.Hour {
		return errors.New("-interval must be 30s to 1h")
	}
	if *newsEvery != 0 && *newsEvery < time.Minute {
		return errors.New("-news-interval must be 0 or at least 1m")
	}
	if *watchEvery != 0 && *watchEvery < time.Minute {
		return errors.New("-watch-interval must be 0 or at least 1m")
	}
	keep, err := datastore.ParseRetention(*retention)
	if err != nil {
		return err
	}
	cfg := daemon.Config{Tickers: *tickers, Indicators: *withIndicators, Interval: *interval, NewsInterval: *newsEvery, Retention: keep,
		RequestGap: pageGap, PID: os.Getpid(), Now: dataNow, Log: log.New(os.Stderr, "okx-mcp daemon: ", log.LstdFlags)}
	if strings.TrimSpace(*instruments) != "" {
		series, err := seriesList(*instruments, *frames)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, s := range series {
			if !seen[s[0]] {
				seen[s[0]] = true
				cfg.Instruments = append(cfg.Instruments, s[0])
			}
			if !seen[s[1]] {
				seen[s[1]] = true
				cfg.Timeframes = append(cfg.Timeframes, s[1])
			}
		}
	}
	if *newsEvery > 0 {
		if !validSource(*source) {
			return fmt.Errorf("unknown news source %q", *source)
		}
		db, src := *newsDB, *source
		cfg.SyncNews = func(ctx context.Context) (int, error) { return collector.SyncPages(ctx, db, src, 1) }
	}
	if len(cfg.Instruments) == 0 && cfg.SyncNews == nil && *watchEvery == 0 {
		return errors.New("nothing to collect: give -instruments, a -news-interval or a -watch-interval")
	}
	token := make([]byte, 6)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	host, _ := os.Hostname()
	cfg.Owner = fmt.Sprintf("%s/%d/%s", host, cfg.PID, hex.EncodeToString(token))
	if cfg.Market, err = publicFetcher(*demo); err != nil {
		return err
	}
	if cfg.Store, err = datastore.Open(ctx, *dir, *demo, true); err != nil {
		return err
	}
	defer cfg.Store.Close()
	if *watchEvery > 0 {
		plugins, err := detectorPlugins(*pluginRoot, *config)
		if err != nil {
			return err
		}
		cfg.Watch, cfg.WatchInterval = watchCollector(cfg.Store, *newsDB, plugins, cfg.Log), *watchEvery
	}
	mode := "live"
	if *demo {
		mode = "demo"
	}
	cfg.Log.Printf("collecting %d pairs × %v into the %s store %s every %s, watch list every %s, no key, no orders", len(cfg.Instruments), cfg.Timeframes, mode, cfg.Store.Path(), cfg.Interval, *watchEvery)
	return daemon.Run(ctx, cfg, *once)
}

func validSource(id string) bool {
	for _, s := range collector.Sources() {
		if s == id {
			return true
		}
	}
	return false
}
