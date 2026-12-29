package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"okx-mcp/internal/daemon"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/marketdata"
	"okx-mcp/internal/news"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/pluginmanager"
	"okx-mcp/internal/watch"
)

// exitStatus ends a command with a code and no error message: watch once
// and wait exit with 3 when an action event appeared.
type exitStatus int

func (e exitStatus) Error() string { return "exit status " + strconv.Itoa(int(e)) }

const actionExit = exitStatus(3)

// blindExit ends watch wait when the watch no longer sees the market.
const blindExit = exitStatus(4)

// warnBlind says on stderr that the absence of events proves nothing.
func warnBlind(ctx context.Context, store *datastore.Store) (watch.Health, error) {
	h, err := watch.Check(ctx, store, dataNow())
	if err == nil && h.Blind {
		fmt.Fprintln(os.Stderr, "warning: "+h.Warning)
	}
	return h, err
}

// noInstruments completes a daemon market for the candle supplier, which
// never lists instruments for the watch.
type noInstruments struct{ daemon.Market }

func (noInstruments) Instruments(context.Context, string) ([]okx.Instrument, error) {
	return nil, errors.New("instrument listing is not available to the watch")
}

// watchSource reads the store, completed with public data from m. plugins
// runs the detector plugins; nil leaves them failing.
func watchSource(store *datastore.Store, m daemon.Market, newsDB string, plugins *pluginmanager.Manager) watch.Live {
	l := watch.Live{
		Candles: marketdata.Supplier{Exchange: noInstruments{m},
			Store: func(context.Context) (*datastore.Store, error) { return store, nil }, Now: dataNow, PageGap: pageGap},
		Tickers:  m.Tickers,
		Store:    store,
		OpenNews: func() (*news.Store, error) { return news.Open(newsDB, false) },
	}
	if plugins != nil {
		l.Plugins = plugins.Detect
	}
	return l
}

// detectorPlugins opens the local plugins for the watch's plugin
// detectors. Without an explicit directory, a missing one only disables
// them.
func detectorPlugins(root, config string) (*pluginmanager.Manager, error) {
	m, err := localPlugins(root, config)
	if err != nil {
		if root != "" || os.Getenv("OKX_PLUGINS_DIR") != "" {
			return nil, err
		}
		return nil, nil
	}
	return &m, nil
}

// checkDetectorPlugins refuses an entry whose plugin detectors cannot run.
func checkDetectorPlugins(m *pluginmanager.Manager, e watch.Entry) error {
	params := e.PluginParams()
	for _, id := range e.Plugins() {
		if m == nil {
			return errors.New("plugin detectors need the plugin directory: see -plugins-dir")
		}
		if err := m.CheckDetector(id, params[id]); err != nil {
			return err
		}
	}
	return nil
}

// parsePluginParams reads -params: a JSON object of parameter objects by
// plugin ID.
func parsePluginParams(s string) (map[string]json.RawMessage, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &out); err != nil || out == nil {
		return nil, errors.New(`-params: a JSON object by plugin ID, such as {"tier-ladder-detector":{"step_pct":2}}`)
	}
	return out, nil
}

// watchCollector runs a pass for the daemon and logs its events.
func watchCollector(store *datastore.Store, newsDB string, plugins *pluginmanager.Manager, logger *log.Logger) func(context.Context, daemon.Market, time.Time) daemon.Collector {
	return func(ctx context.Context, m daemon.Market, now time.Time) daemon.Collector {
		r, err := watch.Run(ctx, store, watchSource(store, m, newsDB, plugins), now)
		c := daemon.Collector{Added: len(r.Events), Errors: r.Errors}
		if err != nil {
			c.Errors = append(c.Errors, err.Error())
		}
		for _, e := range r.Events {
			logger.Printf("watch %s %s %s %s", strings.ToUpper(e.Severity), e.Kind, e.Instrument, e.Message)
		}
		return c
	}
}

func encodeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// runWatch manages the watch list and runs its passes. It needs no key and
// never places, changes or cancels an order.
func runWatch(args []string) error {
	action := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	var target string
	switch action {
	case "add", "remove", "pause", "resume", "ack":
		if len(args) == 0 || strings.HasPrefix(args[0], "-") {
			need := map[string]string{"add": "an instrument", "ack": "event IDs"}[action]
			if need == "" {
				need = "an entry ID"
			}
			return fmt.Errorf("watch %s needs %s first", action, need)
		}
		target, args = args[0], args[1:]
	case "list", "events", "once", "wait", "serve", "add-from-scan", "changes":
	default:
		return errors.New("unknown watch action, see help watch")
	}
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	dir := dataDirFlag(fs)
	demo := demoFlag(fs)
	newsDB := newsDBFlag(fs)
	detectors := fs.String("detectors", "", "add: detectors, NAME[:ARG...][@info|@action] or plugin:ID[@info|@action], separated by commas")
	params := fs.String("params", "", `add: parameters of the plugin detectors, a JSON object by plugin ID such as {"tier-ladder-detector":{"step_pct":2}}`)
	pluginRoot := pluginsDirFlag(fs)
	config := configDirFlag(fs)
	id := fs.String("id", "", "add: entry ID, default the instrument (orders for *)")
	ttl := fs.String("ttl", "", "add, add-from-scan: lifetime such as 7d or 12h; 0 or empty never expires (add-from-scan: default 7d)")
	note := fs.String("note", "", "add, ack: free text, at most 200 characters")
	tags := fs.String("tags", "", "add: up to 5 order tags or strategies the entry follows, such as T-ARB-4,F-SOL-12")
	unacked := fs.Bool("unacked", false, "events: only events not yet acknowledged")
	source := fs.String("source", "user", "add: user or agent")
	held := fs.Bool("held", false, "add: the instrument is held, which makes rises and spikes action events")
	replace := fs.Bool("replace", false, "add: replace an entry with the same ID")
	after := fs.Int64("after", -1, "events, wait: event ID cursor; wait defaults to the latest event")
	since := fs.String("since", "", "events, changes: first time (YYYY-MM-DD or RFC 3339, UTC)")
	severity := fs.String("severity", "", "events: info or action; wait: default action, any for every event")
	instrument := fs.String("instrument", "", "events: one instrument")
	kind := fs.String("kind", "", "events: one event kind, such as big-move or order-touch")
	limit := fs.Int("limit", 100, "events, changes: at most this many, 1 to 1000")
	timeout := fs.Duration("timeout", 0, "wait: give up after this long, 0 waits until an event")
	blindAfter := fs.Duration("blind-after", 15*time.Minute, "wait: exit with 4 once the watch has seen nothing for this long during the wait, 0 never does")
	poll := fs.Duration("poll", 15*time.Second, "wait: time between reads of the store, 1s to 5m")
	interval := fs.Duration("interval", 5*time.Minute, "serve: time between passes, 1m to 1h")
	retention := fs.String("retention", datastore.DefaultRetention.String(), "serve: hourly pruning of stored candles, as daemon -retention")
	file := fs.String("file", "", "add-from-scan: range-scanner output (JSON), or - for stdin")
	top := fs.Int("top", 5, "add-from-scan: best passing pairs to watch, 1 to 50")
	if err := parseActionFlags(fs, args, ""); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var plugins *pluginmanager.Manager
	if action == "add" || action == "once" || action == "serve" {
		var err error
		if plugins, err = detectorPlugins(*pluginRoot, *config); err != nil {
			return err
		}
	}
	if action == "serve" {
		return watchServe(ctx, *dir, *newsDB, *demo, *interval, *retention, plugins)
	}
	store, err := datastore.Open(ctx, *dir, *demo, true)
	if err != nil {
		return err
	}
	defer store.Close()
	now := dataNow()
	switch action {
	case "list":
		list, err := watch.Load(ctx, store)
		if err != nil {
			return err
		}
		if list == nil {
			list = []watch.Entry{}
		}
		if _, err := warnBlind(ctx, store); err != nil {
			return err
		}
		return encodeJSON(os.Stdout, list)
	case "add":
		if *source != "user" && *source != "agent" {
			return errors.New("-source must be user or agent; add-from-scan adds scanner entries")
		}
		life, err := watch.ParseTTL(*ttl)
		if err != nil {
			return err
		}
		e, err := watch.NewEntry(*id, target, strings.Split(*detectors, ","), *source, *note, *held, life, now)
		if err == nil {
			err = e.SetTags(strings.Split(*tags, ","))
		}
		var list map[string]json.RawMessage
		if err == nil {
			list, err = parsePluginParams(*params)
		}
		if err == nil && list != nil {
			err = e.SetParams(list)
		}
		if err == nil {
			err = checkDetectorPlugins(plugins, e)
		}
		if err != nil {
			return err
		}
		if _, err := watch.Add(ctx, store, e, *replace, datastore.OriginCLI); err != nil {
			return err
		}
		return encodeJSON(os.Stdout, e)
	case "remove":
		ok, err := store.RemoveWatchEntry(ctx, target, datastore.OriginCLI, now)
		if err == nil && !ok {
			err = fmt.Errorf("no watch entry %s", target)
		}
		return err
	case "pause", "resume":
		ok, err := store.PauseWatchEntry(ctx, target, action == "pause", datastore.OriginCLI, now)
		if err == nil && !ok {
			err = fmt.Errorf("no watch entry %s", target)
		}
		return err
	case "ack":
		ids, err := eventIDs(target)
		if err == nil {
			err = checkNote(*note)
		}
		if err != nil {
			return err
		}
		done, err := store.AckWatchEvents(ctx, ids, *note, datastore.OriginCLI, now)
		if err != nil {
			return err
		}
		return encodeJSON(os.Stdout, map[string]any{"acknowledged": done, "skipped": skippedIDs(ids, done)})
	case "changes":
		if *limit < 1 || *limit > 1000 {
			return errors.New("-limit must be 1 to 1000")
		}
		var from int64
		if *since != "" {
			if from, _, err = cliWindow(*since, ""); err != nil {
				return errors.New("-since: use YYYY-MM-DD or an RFC 3339 time")
			}
		}
		list, err := store.WatchChanges(ctx, from, *limit)
		if err != nil {
			return err
		}
		return encodeJSON(os.Stdout, changeViews(list))
	case "events":
		f, err := eventFilter(*after, *since, *severity, *instrument, *kind, *limit)
		if err != nil {
			return err
		}
		f.Unacked = *unacked
		list, err := store.WatchEvents(ctx, f)
		if err != nil {
			return err
		}
		if _, err := warnBlind(ctx, store); err != nil {
			return err
		}
		return encodeJSON(os.Stdout, watch.View(list))
	case "once":
		m, err := publicFetcher(*demo)
		if err != nil {
			return err
		}
		r, err := watch.Run(ctx, store, watchSource(store, m, *newsDB, plugins), now)
		if err != nil {
			return err
		}
		if err := encodeJSON(os.Stdout, r); err != nil {
			return err
		}
		if r.Actions > 0 {
			return actionExit
		}
		return nil
	case "wait":
		return watchWait(ctx, store, *after, *severity, *timeout, *poll, *blindAfter)
	case "add-from-scan":
		life := 7 * 24 * time.Hour
		if *ttl != "" {
			if life, err = watch.ParseTTL(*ttl); err != nil {
				return err
			}
		}
		return addFromScan(ctx, store, *file, *top, life, now)
	}
	return nil
}

// eventIDs reads 1 to 100 event IDs separated by commas.
func eventIDs(s string) ([]int64, error) {
	var ids []int64
	for _, part := range strings.Split(s, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id < 1 {
			return nil, fmt.Errorf("event IDs are positive numbers separated by commas, got %q", part)
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 100 {
		return nil, errors.New("at most 100 event IDs at once")
	}
	return ids, nil
}

func checkNote(note string) error {
	if len([]rune(note)) > 200 || strings.ContainsFunc(note, func(r rune) bool { return r < 0x20 }) {
		return errors.New("note: at most 200 characters, no control characters")
	}
	return nil
}

// skippedIDs are the requested events not acknowledged now: unknown,
// pruned or acknowledged before.
func skippedIDs(asked, done []int64) []int64 {
	out := []int64{}
	for _, id := range asked {
		if !slices.Contains(done, id) {
			out = append(out, id)
		}
	}
	return out
}

type changeView struct {
	datastore.WatchChange
	Time string `json:"time"`
}

func changeViews(list []datastore.WatchChange) []changeView {
	out := make([]changeView, len(list))
	for i, c := range list {
		out[i] = changeView{c, time.UnixMilli(c.TsMS).UTC().Format(time.RFC3339)}
	}
	return out
}

func eventFilter(after int64, since, severity, instrument, kind string, limit int) (datastore.WatchFilter, error) {
	f := datastore.WatchFilter{After: max(after, 0), Severity: severity, Instrument: strings.ToUpper(instrument), Kind: kind, Limit: limit}
	if severity != "" && severity != watch.Info && severity != watch.Action {
		return f, errors.New("-severity must be info or action")
	}
	if limit < 1 || limit > 1000 {
		return f, errors.New("-limit must be 1 to 1000")
	}
	if since != "" {
		ms, _, err := cliWindow(since, "")
		if err != nil {
			return f, errors.New("-since: use YYYY-MM-DD or an RFC 3339 time")
		}
		f.Since = ms
	}
	return f, nil
}

// watchWait blocks until a new event at the wanted severity is stored,
// prints the new events and exits 3 when one is an action.
func watchWait(ctx context.Context, store *datastore.Store, after int64, severity string, timeout, poll, blindAfter time.Duration) error {
	if blindAfter < 0 {
		return errors.New("-blind-after must be 0 or more")
	}
	if poll < time.Second || poll > 5*time.Minute {
		return errors.New("-poll must be 1s to 5m")
	}
	switch severity {
	case "":
		severity = watch.Action
	case "any":
		severity = ""
	case watch.Info, watch.Action:
	default:
		return errors.New("-severity must be action, info or any")
	}
	if after < 0 {
		last, err := store.LastWatchEvent(ctx)
		if err != nil {
			return err
		}
		after = last
	}
	began := time.Now()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	for {
		list, err := store.WatchEvents(ctx, datastore.WatchFilter{After: after, Severity: severity, Limit: 1000})
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if len(list) > 0 {
			if err := encodeJSON(os.Stdout, watch.View(list)); err != nil {
				return err
			}
			for _, e := range list {
				if e.Severity == watch.Action {
					return actionExit
				}
			}
			return nil
		}
		// Counted from the start of the wait: called in a loop on a dead
		// watch, each call still waits before it says so again.
		if blindAfter > 0 && time.Since(began) >= blindAfter {
			h, err := watch.Check(ctx, store, dataNow())
			if err != nil && ctx.Err() == nil {
				return err
			}
			if h.Blind {
				fmt.Fprintln(os.Stderr, "warning: "+h.Warning)
				return blindExit
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(poll):
		}
	}
}

// watchServe runs the watch passes alone, as a daemon without other
// collectors: one daemon per store.
func watchServe(ctx context.Context, dir, newsDB string, demo bool, interval time.Duration, retention string, plugins *pluginmanager.Manager) error {
	if interval < time.Minute || interval > time.Hour {
		return errors.New("-interval must be 1m to 1h")
	}
	keep, err := datastore.ParseRetention(retention)
	if err != nil {
		return err
	}
	token := make([]byte, 6)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	host, _ := os.Hostname()
	logger := log.New(os.Stderr, "okx-mcp watch: ", log.LstdFlags)
	cfg := daemon.Config{Interval: interval, WatchInterval: interval, Retention: keep, RequestGap: pageGap, PID: os.Getpid(), Now: dataNow, Log: logger,
		Owner: fmt.Sprintf("%s/%d/%s", host, os.Getpid(), hex.EncodeToString(token))}
	if cfg.Market, err = publicFetcher(demo); err != nil {
		return err
	}
	if cfg.Store, err = datastore.Open(ctx, dir, demo, true); err != nil {
		return err
	}
	defer cfg.Store.Close()
	cfg.Watch = watchCollector(cfg.Store, newsDB, plugins, logger)
	logger.Printf("watching the list of %s every %s, no key, no orders", cfg.Store.Path(), interval)
	return daemon.Run(ctx, cfg, false)
}

// scanOutput is the part of a range-scanner result the watch reads.
type scanOutput struct {
	Steps   []float64 `json:"steps"`
	Results []struct {
		Instrument string  `json:"instrument"`
		Passed     bool    `json:"passed"`
		Score      float64 `json:"score"`
	} `json:"results"`
}

// addFromScan watches the best passing pairs of a range-scanner run, as
// scanner entries. A scanner entry the scan rejects twice in a row is
// removed; user and agent entries are never touched.
func addFromScan(ctx context.Context, store *datastore.Store, path string, top int, ttl time.Duration, now time.Time) error {
	if path == "" {
		return errors.New("add-from-scan needs -file")
	}
	if top < 1 || top > 50 {
		return errors.New("-top must be 1 to 50")
	}
	in := io.Reader(os.Stdin)
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	}
	var scan scanOutput
	if err := json.NewDecoder(io.LimitReader(in, 8<<20)).Decode(&scan); err != nil {
		return fmt.Errorf("not a range-scanner output: %w", err)
	}
	if len(scan.Steps) == 0 {
		return errors.New("not a range-scanner output: no steps")
	}
	step := scan.Steps[0]
	for _, s := range scan.Steps {
		step = min(step, s)
	}
	existing, err := watch.Load(ctx, store)
	if err != nil {
		return err
	}
	byID := map[string]watch.Entry{}
	for _, e := range existing {
		byID[e.ID] = e
	}
	report := struct {
		Added   []string `json:"added"`
		Kept    []string `json:"kept_user_entries,omitempty"`
		Missed  []string `json:"rejected_once,omitempty"`
		Removed []string `json:"removed"`
	}{Added: []string{}, Removed: []string{}}
	state := map[string]string{}
	added := 0
	for _, r := range scan.Results {
		e, known := byID[r.Instrument]
		missKey := "scan-miss:" + r.Instrument
		if !r.Passed {
			if known && e.Source == "scanner" {
				if prev, _, _ := store.WatchState(ctx, missKey); prev == "1" {
					if _, err := store.RemoveWatchEntry(ctx, e.ID, datastore.OriginScanner, now); err != nil {
						return err
					}
					report.Removed = append(report.Removed, e.ID)
					state[missKey] = "0"
				} else {
					report.Missed = append(report.Missed, e.ID)
					state[missKey] = "1"
				}
			}
			continue
		}
		state[missKey] = "0"
		if added >= top {
			continue
		}
		added++
		if known && e.Source != "scanner" {
			report.Kept = append(report.Kept, e.ID)
			continue
		}
		specs := []string{fmt.Sprintf("range-swing:%s:1", strconv.FormatFloat(math.Round(step*10000)/100, 'f', -1, 64)), "big-move", "news-risk"}
		entry, err := watch.NewEntry(r.Instrument, r.Instrument, specs, "scanner", fmt.Sprintf("range-scanner score %.4g", r.Score), false, ttl, now)
		if err != nil {
			return err
		}
		if _, err := watch.Add(ctx, store, entry, true, datastore.OriginScanner); err != nil {
			return err
		}
		report.Added = append(report.Added, entry.ID)
	}
	if err := store.SetWatchState(ctx, state, now); err != nil {
		return err
	}
	return encodeJSON(os.Stdout, report)
}
