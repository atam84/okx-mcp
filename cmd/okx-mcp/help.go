package main

import (
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"okx-mcp/internal/mcpserver"
)

//go:embed VERSION
var version string

func init() { version = strings.TrimSpace(version) }

type command struct {
	name, summary, syntax, example string
	run                            func([]string) error
}

// Keep dispatch, top-level help and examples together. Each command's
// FlagSet supplies the actual option names, descriptions and defaults.
func commands() []command {
	return []command{
		{"serve", "Start the local MCP server on stdin/stdout (read-only by default).", "[options]", "serve -hide-amounts", runServe},
		{"mobile", "Serve four public tools over authenticated private HTTPS.", "-listen IP:PORT -cert FILE -key FILE -token-file FILE", "", runMobile},
		{"news", "Collect public news, inspect local history or run approved news plugins.", "sources|sync|sync-prices|prices|latest|history|search|portfolio|calendar|dashboard|alerts|unlocks [options]\n       okx-mcp news import-unlocks -file FILE [-source NAME] [options]\n       okx-mcp news impact|backtest|compare -input FILE|-", "news latest -asset ADA,SOL", runNews},
		{"books", "Stream, record or replay a Spot order book.", "-instrument PAIR [-record FILE | -replay FILE] [options]", "books -instrument BTC-USDT -updates 0", runBooks},
		{"scan", "Watch Spot liquidity and report changes as JSON lines.", "-pairs PAIR[,PAIR...] [options]", "scan -pairs BTC-USDT,ETH-USDT -count 1", runScan},
		{"alerts", "Notify locally when a Spot price crosses a threshold.", "-rules FILE -state FILE [-replay FILE | -interval DURATION] [options]", "alerts -rules examples/alerts.json -state alerts.json -replay examples/prices.json", runAlerts},
		{"backtest", "Replay a Spot strategy offline, or backtest a tier ladder on candles.", "-input FILE|- [-dashboard FILE]  |  ladder -instrument PAIR [options]", "backtest ladder -instrument OP-USDT -steps 1.5,2,3", runBacktest},
		{"paper", "Replay a paper journal or append simulated events.", "-journal DIR [-input FILE|-]", "paper -journal state/paper -input examples/paper/entry.json", runPaper},
		{"automate", "Simulate DCA, a grid or entry and exit rules.", "-input FILE [-watch DURATION -count N] [-journal FILE]", "automate -input examples/automation/dca.json", runAutomate},
		{"plugins", "Inspect, install, approve and run trusted local plugins.", "list|scan|doctor [options]\n       okx-mcp plugins install [ID] -from DIR [-dry-run] [options]\n       okx-mcp plugins info|help|validate|enable|disable|test ID [options]\n       okx-mcp plugins run ID -input FILE|- [options]", "plugins list", runPlugins},
		{"config", "Inspect configuration paths, generate a template or validate JSON options.", "[paths|validate] [-config FILE] [-config-dir DIR] [-plugins-dir DIR] [-demo] [-json]\n       okx-mcp config example|options", "config paths", runConfig},
		{"setup", "Check and store an API key in the OS keychain.", "[-demo]", "setup -demo", runSetup},
		{"status", "Check the configured key and its permissions.", "[-demo]", "status -demo", runStatus},
		{"forget", "Remove the stored key for the selected environment.", "[-demo]", "", runForget},
		{"risk", "Show the drawdown baseline or rebase it after a withdrawal.", "[show [-offline] | rebase [-confirm]] [-demo] [-max-drawdown-bps N]", "risk show -demo", runRisk},
		{"daemon", "Collect public candles, tickers and news into the data store.", "[run|status] [-instruments PAIR,...] [options]", "daemon -instruments BTC-USDT,ETH-USDT,SOL-USDT -timeframes 5m,1h,1d_okx", runDaemon},
		{"watch", "Watch pairs with built-in or plugin detectors and record events, without a key.", "[list|add PAIR|remove ID|pause ID|resume ID|ack IDS|events|changes|once|wait|serve|add-from-scan] [options]", "watch add SOL-USDT -detectors price-cross:65.16:up,big-move -ttl 7d", runWatch},
		{"journal", "Sync, list and label the order journal and its results by strategy.", "[show|sync|pnl|label] [options]", "journal pnl -strategy T -detail", runJournal},
		{"value", "Follow the account's value against the money put in, by day or month.", "[report|record|flows|import] [options]", "value report -by month", runValue},
		{"reconcile", "Compare expected open orders with OKX and recent fills with the journal.", "[-file FILE|-] [-fills-since DATE] [-fix-journal] [-demo]", "reconcile -file expected.json", runReconcile},
		{"data", "Inspect, verify, complete and export the local data store.", "[stats|verify|import|backfill|export|prune|vacuum] [options]", "data backfill -instrument BTC-USDT,ETH-USDT -timeframe 1h,1d_okx -days 90", runData},
		{"indicators", "Show, compute and export the indicators of the stored candles, without a key.", "[show|update|rebuild|export] [options]", "indicators show -instrument SOL-USDT -timeframe 1h -limit 24", runIndicators},
		{"snapshot", "Export Trading balances to private JSON or CSV files.", "[-format json|csv|both] [-out DIR] [-demo]", "snapshot -format csv -demo", runSnapshot},
		{"buckets", "Show or configure core and trading allocations.", "show|set [options]", "buckets show", runBuckets},
		{"archive", "Sync fills with a read-only key or inspect a local archive.", "-file FILE [-market MARKET] [-since DATE] [-demo]\n       okx-mcp archive -file FILE -show", "archive -file spot.json -show", runArchive},
		{"equity", "Track Trading equity in USD and separate external flows.", "-file FILE [-record [-demo] | -input FILE] [-svg FILE]", "equity -file series.json -input examples/equity.json -svg equity.svg", runEquity},
		{"dashboard", "Create a private HTML report from a file or a read-only account.", "-out FILE (-input FILE | -account [-demo]) [-equity FILE] [-alerts FILE]", "dashboard -input examples/account.json -out portfolio.html", runDashboard},
	}
}

func lookup(name string) (command, bool) {
	for _, c := range commands() {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, "okx-mcp %s  |  OKX market data, simulation and account tools\n\n", version)
	fmt.Fprintln(w, "Usage: okx-mcp <command> [options]")
	fmt.Fprintln(w, "       okx-mcp help <command>   or   okx-mcp <command> --help")
	for _, c := range commands() {
		switch c.name {
		case "serve":
			fmt.Fprintln(w, "\nMCP servers")
		case "news":
			fmt.Fprintln(w, "\nPublic markets · no key")
		case "backtest":
			fmt.Fprintln(w, "\nSimulation · no key or real orders")
		case "plugins":
			fmt.Fprintln(w, "\nLocal plugins · approval required to run")
		case "config":
			fmt.Fprintln(w, "\nConfiguration and API keys")
		case "daemon":
			fmt.Fprintln(w, "\nLocal data store · public market history, no key")
		case "snapshot":
			fmt.Fprintln(w, "\nPortfolio and reports")
		}
		fmt.Fprintf(w, "  %-11s %s\n", c.name, c.summary)
	}
	fmt.Fprintln(w, `
Help and version
  help        Show this page, command options or 'help env'.
  version     Print the build version.

Try offline from the repository root
  okx-mcp automate -input examples/automation/dca.json

Trading is off by default. Use -demo with a separate demo key where supported.`)
}

func printCommandHelp(fs *flag.FlagSet) {
	w := fs.Output()
	c, _ := lookup(fs.Name())
	switch fs.Name() {
	case "buckets show":
		c = command{name: fs.Name(), summary: "Read the local allocation file.", syntax: "[-file PATH] [-config-dir DIR]"}
	case "buckets set":
		c = command{name: fs.Name(), summary: "Update allocations. New trading assets require an account lookup.", syntax: "[options]", example: "buckets set -core BTC,ETH -trading USDT"}
	case "backtest ladder":
		c = command{name: fs.Name(), summary: "Backtest a Spot tier ladder on closed public candles.", syntax: "-instrument PAIR [options]", example: "backtest ladder -instrument OP-USDT -steps 1.5,2,3"}
	}
	fmt.Fprintf(w, "Usage: okx-mcp %s %s\n\n%s\n", c.name, c.syntax, c.summary)
	switch c.name {
	case "plugins":
		fmt.Fprintln(w, "list and scan read the current directory contents. LANGUAGE is declared by the plugin.\ninfo and help show the manifest, schemas and example for one ID.\ninstall copies one ID or all packages from an absolute directory without overwriting or approving them.\nvalidate and doctor check schemas without execution. enable trusts the local program.\ntest runs the example. run reads JSON. Both require approval. disable revokes it.")
	case "config":
		fmt.Fprintln(w, "Alias: okx-mcp --config-paths. No account access or file creation.\nexample writes a demo template. options lists keys and types. validate checks keys and types offline.")
	case "serve":
		fmt.Fprintln(w, "Public data and simulations work without an API key.\nlist_skills shows 13 examples. run_skill uses approved plugins only.\nAfter approving a plugin locally, call refresh_plugins or restart serve.\nNew exposure requires a risk plan. Use 'okx-mcp help env' for defaults.")
	case "risk":
		fmt.Fprintln(w, "show reads the stored peak and current Trading equity with a read-only check of the key.\n-offline lists stored peaks without contacting OKX. The directory name is a hash, not the UID.\nrebase replaces the peak with current equity. It prints the change and stops unless -confirm is given\non the command line, then appends it to rebase.jsonl. The MCP server can only raise the peak.")
	case "backtest ladder":
		fmt.Fprintln(w, ladderHelp)
	case "watch":
		fmt.Fprintln(w, "add watches a Spot USDT pair, or * for every pair with an open order in the journal (order-touch only).\n"+
			"Detectors: price-cross:PRICE:up|down, big-move[:PCT_1H:PCT_4H], rsi[:LOW:DROP_24H:HIGH:RISE_24H],\n"+
			"volume-spike[:RATIO:PCT_1H], daily-close-level:PRICE:below|above:1d|1d_okx, regime:SMA_DAYS:1d|1d_okx,\n"+
			"news-risk, order-touch, range-swing:STEP_PCT:MIN_PER_DAY[:HOURS]. Add @info or @action to set the severity.\n"+
			"plugin:ID runs an approved plugin that declares the watch-detector capability, such as\n"+
			"plugin:tier-ladder-detector, at most 3 an entry; -params '{\"ID\":{...}}' gives its parameters, checked\n"+
			"against its input schema. The pass gives it the pair's candles, its parameters and its last state.\n"+
			"A pass reads public candles (store first, then OKX), one tickers request, the journal's open orders and\n"+
			"local news, and records new events; the same event repeats only after its cooldown (4h; spikes and\n"+
			"ranges 24h; daily closes 36h; news 7 days). once runs one pass, wait blocks until a new action event:\n"+
			"both exit with 3 when an action event appeared. wait exits with 4 when the watch itself sees nothing for\n"+
			"-blind-after: no pass runs, or OKX gives no data. A pass without data for 10 minutes records watch-blind,\n"+
			"then watch-restored. list and events warn on stderr when the watch is blind. serve runs passes every -interval, as a daemon with\n"+
			"the watch only; daemon run also runs them every -watch-interval. add-from-scan watches the best\n"+
			"passing pairs of a range-scanner output as scanner entries and removes one the scan rejects twice.\n"+
			"ack 12,13 -note TEXT marks events as handled; events -unacked shows the others. changes lists every\n"+
			"change to the list, from this terminal (cli), an agent (mcp, with serve -enable-watch-write), the\n"+
			"scanner or an expiry. No key is loaded and no order can be placed, changed or canceled. Events and\n"+
			"changes are kept 90 days.")
	case "daemon":
		fmt.Fprintln(w, "run collects until interrupted: each pass completes the last 600 closed periods of every pair and timeframe,\nstores a ticker snapshot per pair, syncs news every -news-interval, runs the watch list every -watch-interval and prunes hourly with -retention.\nThe watch runs approved detector plugins from -plugins-dir with the approvals of -config-dir.\nNo key is loaded and no order can be sent. One daemon per store: a second one refuses to start\nwhile the first renews its lease. status shows the lease and the last run of each collector.")
	case "indicators":
		fmt.Fprintln(w, "RSI 14, ATR 14, EMA 20 and 50, SMA 20, 50 and 200, MACD 12-26-9, Bollinger bands and the volume over the mean of\n"+
			"the 20 candles before, for 5m, 1h, 4h, 1d and 1d_okx candles. Each value uses exactly 250 consecutive closed\n"+
			"candles, so it never changes and can be computed again at any time. The daemon keeps them for its pairs.\n"+
			"show lists the last closed candles and their crossings, reading OKX's public candles only when some are\n"+
			"missing; -current adds provisional values at the last price, never stored. update computes what is missing for\n"+
			"every stored series, or -instrument and -timeframe. rebuild computes all of it again. export writes CSV.\n"+
			"No key is loaded. Indicators describe past prices and are no trading signal by themselves.")
	case "data":
		fmt.Fprintln(w, "stats, verify and export only read. verify exits with an error on gaps, conflicts or damage, and lists skipped legacy files.\nimport copies the JSON candle cache of earlier versions; files stay in place.\nbackfill completes closed public candles from OKX, without a key. Stored candles never change.\nprune applies -retention; vacuum compacts the file. Live and demo stores are separate (-demo).")
	case "journal":
		fmt.Fprintln(w, "show and pnl sync with OKX first (signed GET requests only), unless -offline. sync only syncs.\n"+
			"Orders placed with a tag keep it in the journal; OKX receives its letters and digits, cut to 16.\n"+
			"label tags orders after the fact, in the journal only, never on OKX: one JSON object per line,\n"+
			"{\"order_id\":\"…\",\"tag\":\"T-ARB-4\",\"closes\":\"<sale order ID>\",\"note\":\"…\"}. A later label replaces an\n"+
			"earlier one; empty tag and closes remove it. pnl groups by the tag prefix before the first dash: sell-first\n"+
			"round trips as tiers.py (coins gained at the buy-back price plus the quote left), average cost otherwise.")
	case "value":
		fmt.Fprintln(w, "report and record take a snapshot (Trading, Funding, Simple Earn Flexible) unless one is under 5 minutes old,\n"+
			"and read the deposit and withdrawal histories since the baseline: signed GET requests, keeping only currency,\n"+
			"amount, time and state. report -offline reads the stored history only.\n"+
			"Every action but report -offline reads the account configuration with the stored key (Read is enough) to\n"+
			"file the rows under the key's account, import included even though it reads a file.\n"+
			"Money in = baseline at its prices + deposits - withdrawals at their value on arrival. Hold = baseline and deposits\n"+
			"kept as they came, at current prices (track.py). Market = hold - money in; trading = value - hold.\n"+
			"import reads a baseline, deposits, withdrawals and snapshots in the shape of okx-trading's state.json; other keys\n"+
			"are ignored, and an imported baseline replaces the previous one. Without one, the first snapshot is the baseline.\n"+
			"flows compares the declared flows with the detected ones. Detected flows count only after flows -accept, given\n"+
			"on the command line: from -from, or from now. P2P and card purchases are never detected: import them.")
	case "reconcile":
		fmt.Fprintln(w, "Signed GET requests only. Without -file, the expected orders are the journal's open orders.\n"+
			"-file lists the orders believed open, as a JSON array or one object per line: order_id or client_order_id,\n"+
			"instrument, and optionally kind (order or algo), side, price, trigger_price, size, filled, state and tag.\n"+
			"The report lists missing orders with OKX's final state, unexpected open orders, differences and fills\n"+
			"the journal lacks. It exits with an error when anything differs. -fix-journal then updates the local\n"+
			"journal from OKX; the account and the file never change.")
	case "mobile":
		fmt.Fprintln(w, "Requires a private or loopback IP, TLS 1.3 and a private token file.\nOnly the /mcp endpoint is exposed. No OKX credentials are loaded.")
	case "alerts", "automate":
		fmt.Fprintln(w, "Replay input and public polling are separate modes.")
	case "archive":
		fmt.Fprintln(w, "Use -show alone with -file for offline access. Sync defaults to SPOT.")
	}
	fmt.Fprintln(w, "\nOptions")
	fs.PrintDefaults()
	if c.example != "" {
		fmt.Fprintf(w, "\nExample\n  okx-mcp %s\n", c.example)
	}
}

const environmentHelp = `Environment

Credentials override the OS keychain. Supply all three together.
  OKX_API_KEY           API key
  OKX_API_SECRET        Secret key
  OKX_API_PASSPHRASE    API passphrase

Defaults for supported flags (explicit flags take precedence)
  OKX_DEMO              Use demo credentials and simulated funds
  OKX_ENABLE_TRADING    Register optional trading tools in serve
  OKX_MAX_ORDER_USDT    Per-order value limit (default ` + mcpserver.DefaultMaxOrderUSDT + ` USDT)
  OKX_HIDE_AMOUNTS      Hide account amounts in serve and block dashboard exports
  Boolean values accepted as true: 1, true, yes.

Local files and caches
  OKX_NEWS_DB           Absolute path of the local news database
  OKX_PLUGINS_DIR       Absolute directory of installed local plugins
  OKX_CONFIG_FILE       Optional JSON options file, overridden by -config FILE
  OKX_CONFIG_DIR        Absolute base directory for buckets, risk state and plugin approvals
  OKX_BUCKETS_FILE      Core and trading allocations
  OKX_DATA_DIR          Local data store (live.db, demo.db): candles and ticker snapshots
  OKX_CANDLES_DIR       Candle cache of earlier versions, imported into the data store
  OKX_BOOKS_DIR         Latest verified public MCP order book captures
`

func helpFlag(arg string) bool { return arg == "-h" || arg == "-help" || arg == "--help" }

func dispatch(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return 2
	}
	name, rest := args[0], args[1:]
	if name == "--config-paths" || name == "-config-paths" {
		name = "config"
	}
	if name == "help" || helpFlag(name) {
		switch {
		case len(rest) == 0 || len(rest) == 1 && (rest[0] == "help" || helpFlag(rest[0])):
			printUsage(os.Stdout)
			return 0
		case len(rest) == 1 && rest[0] == "env":
			fmt.Print(environmentHelp)
			return 0
		case len(rest) == 1:
			name, rest = rest[0], []string{"--help"}
		case len(rest) == 2 && rest[0] == "plugins" && pluginAction(rest[1]):
			name, rest = "plugins", []string{"--help"}
		case len(rest) == 2 && rest[0] == "config" && rest[1] == "paths":
			name, rest = "config", []string{"--help"}
		case len(rest) == 2 && rest[0] == "buckets" && (rest[1] == "show" || rest[1] == "set"):
			name, rest = "buckets", []string{rest[1], "--help"}
		case len(rest) == 2 && rest[0] == "backtest" && rest[1] == "ladder":
			name, rest = "backtest", []string{"ladder", "--help"}
		default:
			fmt.Fprintln(os.Stderr, "Usage: okx-mcp help [command | config paths | plugins list | buckets show | buckets set | backtest ladder | env]")
			return 2
		}
	}
	if name == "version" || name == "--version" || name == "-version" {
		if len(rest) == 0 {
			fmt.Println(version)
			return 0
		}
		if len(rest) == 1 && helpFlag(rest[0]) {
			fmt.Println("Usage: okx-mcp version\nPrint the build version.")
			return 0
		}
		fmt.Fprintln(os.Stderr, "Usage: okx-mcp version")
		return 2
	}
	c, ok := lookup(name)
	if !ok {
		fmt.Fprintf(os.Stderr, "Unknown command %q. Try 'okx-mcp help'.\n", name)
		return 2
	}
	if err := c.run(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		var code exitStatus
		if errors.As(err, &code) {
			return int(code)
		}
		fmt.Fprintf(os.Stderr, "Error: %s\nTry 'okx-mcp help %s'.\n", err, name)
		return 1
	}
	return 0
}
