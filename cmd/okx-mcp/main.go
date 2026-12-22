// Command okx-mcp is a local MCP server that gives AI clients access to the
// user's OKX account: read-only by default, with opt-in trading.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/big"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/credentials"
	"okx-mcp/internal/export"
	"okx-mcp/internal/journal"
	"okx-mcp/internal/keyuse"
	"okx-mcp/internal/localdata"
	"okx-mcp/internal/mcpserver"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

const (
	envHideAmounts = "OKX_HIDE_AMOUNTS"
	envDemo        = "OKX_DEMO"
	envTrading     = "OKX_ENABLE_TRADING"
	envMaxOrder    = "OKX_MAX_ORDER_USDT"
)

func main() {
	os.Exit(dispatch(os.Args[1:]))
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	return parseActionFlags(fs, args, "")
}

func parseActionFlags(fs *flag.FlagSet, args []string, action string) error {
	config := fs.String("config", os.Getenv(envFile), "JSON options file (default: $OKX_CONFIG_FILE)")
	if len(args) == 1 && helpFlag(args[0]) {
		fs.SetOutput(os.Stdout)
	}
	fs.Usage = func() { printCommandHelp(fs) }
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return applyOptions(fs, action, *config)
}

func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func demoFlag(fs *flag.FlagSet) *bool {
	return fs.Bool("demo", envBool(envDemo), "use OKX demo trading (simulated funds) and the demo API key")
}

// accountClient builds a client that can read the account but never trade,
// for the terminal commands.
func accountClient(demo bool) (*okx.Client, credentials.Credentials, error) {
	return accountClientIn("", demo)
}

// accountClientIn also records key use under the configuration directory.
func accountClientIn(dir string, demo bool) (*okx.Client, credentials.Credentials, error) {
	creds, err := credentials.Load(demo)
	if err != nil {
		return nil, creds, err
	}
	auth, err := creds.Auth()
	if err != nil {
		return nil, creds, err
	}
	opts := okx.Options{Auth: auth, Demo: demo}
	if store := keyStore(dir, demo, creds); store != nil {
		opts.OnSigned = store.Touch
	}
	client, err := okx.NewProductionClient(opts)
	return client, creds, err
}

// keyStore is nil without a usable configuration directory: recording key
// use is advisory and never blocks a command.
func keyStore(dir string, demo bool, creds credentials.Credentials) *keyuse.Store {
	root, err := localdata.ConfigDir(dir)
	if err != nil || strings.TrimSpace(creds.APIKey) == "" {
		return nil
	}
	return keyuse.Open(root, demo, strings.TrimSpace(creds.APIKey))
}

// checkReadKey refuses keys with Withdraw (or unknown) permissions before a
// terminal command reads the account. A Trade key is fine here: these
// commands are not driven by a model, and their client cannot send orders.
func checkReadKey(ctx context.Context, client *okx.Client) error {
	cfg, err := client.AccountConfig(ctx)
	if err != nil {
		return fmt.Errorf("permission check: %w", err)
	}
	if perms := okx.EvaluatePermissions(cfg, true, client.Demo()); !perms.Accepted {
		return fmt.Errorf("refusing to read account data: %s", perms.Summary)
	}
	return nil
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	dir := configDirFlag(fs)
	hide := fs.Bool("hide-amounts", envBool(envHideAmounts), "hide quantities, values and totals; keep prices and allocation percentages")
	demo := demoFlag(fs)
	trading := fs.Bool("enable-trading", envBool(envTrading), "add the order tools; the API key then needs Trade permission")
	watchWrite := fs.Bool("enable-watch-write", false, "add watch_add, watch_remove, watch_pause and ack_watch_event, which change the local watch list (logged), never the account")
	pluginRoot := pluginsDirFlag(fs)
	newsDB := newsDBFlag(fs)
	dataDir := dataDirFlag(fs)
	risk := fs.String("max-risk-usdt", mcpserver.DefaultRiskUSDT, "maximum planned loss per entry or batch, USDT")
	drawdown := fs.Int("max-drawdown-bps", mcpserver.DefaultDrawdownBps, "suspend new exposure at this equity drawdown in basis points")
	leverage := fs.Int("max-leverage", 0, "allow isolated linear swap leverage changes up to N, requires -enable-trading")
	maxOrderDefault := strings.TrimSpace(os.Getenv(envMaxOrder))
	if maxOrderDefault == "" || strings.HasPrefix(maxOrderDefault, "${") {
		maxOrderDefault = mcpserver.DefaultMaxOrderUSDT
	}
	maxOrder := fs.String("max-order-usdt", maxOrderDefault, "largest estimated value of one order that can open or add to a position, in USDT")
	budgetsFile := fs.String("budgets", "", "absolute path of a JSON file of budgets by strategy, applied to Spot buys and read before each one (off when empty)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	paths, err := serverPaths(*dir)
	if err != nil {
		return err
	}
	plugins, err := localPlugins(*pluginRoot, *dir)
	if err != nil && (*pluginRoot != "" || os.Getenv("OKX_PLUGINS_DIR") != "") {
		return err
	}
	if *dataDir != "" && !filepath.IsAbs(*dataDir) {
		return errors.New("-data-dir must be absolute")
	}
	if *budgetsFile != "" {
		if !filepath.IsAbs(*budgetsFile) {
			return errors.New("-budgets must be an absolute path")
		}
		if _, err := journal.LoadBudgets(*budgetsFile); err != nil {
			return err
		}
	}
	if !regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`).MatchString(*risk) {
		return fmt.Errorf("-max-risk-usdt must be a positive decimal")
	}
	capRisk, _ := new(big.Rat).SetString(*risk)
	if capRisk.Sign() <= 0 {
		return fmt.Errorf("-max-risk-usdt must be positive")
	}
	if *drawdown < 1 || *drawdown >= 10000 {
		return fmt.Errorf("-max-drawdown-bps must be 1 to 9999")
	}
	if *leverage < 0 || (*leverage > 0 && !*trading) {
		return fmt.Errorf("-max-leverage must be nonnegative and requires -enable-trading when positive")
	}
	limit, ok := new(big.Rat).SetString(strings.TrimSpace(*maxOrder))
	if !ok || limit.Sign() <= 0 {
		return fmt.Errorf("-max-order-usdt must be a positive number of USDT, got %q", *maxOrder)
	}
	// stdout carries MCP messages, so diagnostics go to stderr only.
	logger := log.New(os.Stderr, "okx-mcp: ", 0)

	var auth *okx.Auth
	creds, credErr := credentials.Load(*demo)
	if credErr == nil {
		auth, credErr = creds.Auth()
	}
	mode := "read-only"
	if *trading {
		mode = fmt.Sprintf("trading enabled, at most %s USDT per order", portfolio.FormatDecimal(limit, 2))
	}
	if *leverage > 0 {
		mode += fmt.Sprintf(", isolated swap leverage settings up to %dx", *leverage)
	}
	if *demo {
		mode += ", demo trading"
	}
	if *watchWrite {
		mode += ", watch list writes"
	}
	if *budgetsFile != "" {
		mode += ", strategy budgets"
	}
	if credErr != nil {
		logger.Printf("account tools disabled: %v", credErr)
	} else {
		logger.Printf("using key %s from the %s (%s)", creds.MaskedKey(), creds.Source, mode)
	}
	clientOpts := okx.Options{Auth: auth, Demo: *demo, Trading: *trading, MaxLeverage: *leverage}
	var keyUse *keyuse.Store
	if credErr == nil {
		if keyUse = keyStore(*dir, *demo, creds); keyUse != nil {
			clientOpts.OnSigned = keyUse.Touch
		}
	}
	client, err := okx.NewProductionClient(clientOpts)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := mcpserver.New(client, mcpserver.Options{NewsDB: *newsDB, Version: version, BucketsFile: paths.Buckets, RiskDir: paths.Risk, HideAmounts: *hide, CredentialsErr: credErr,
		Trading: *trading, MaxLeverage: *leverage, Plugins: plugins, MaxRiskUSDT: capRisk, MaxDrawdownBps: *drawdown, MaxOrderUSDT: limit, Demo: *demo, KeyUse: keyUse, DataDir: *dataDir, WatchWrite: *watchWrite, BudgetsFile: *budgetsFile})
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func printPermissions(cfg okx.AccountConfig, demo bool) {
	readOnly := okx.EvaluatePermissions(cfg, false, demo)
	trading := okx.EvaluatePermissions(cfg, true, demo)
	var perms []string
	for _, p := range []struct {
		on   bool
		name string
	}{{readOnly.Read, "Read"}, {readOnly.Trade, "Trade"}, {readOnly.Withdraw, "Withdraw"}} {
		if p.on {
			perms = append(perms, p.name)
		}
	}
	if len(perms) == 0 {
		perms = []string{"none"}
	}
	fmt.Printf("Permissions:  %s\n", strings.Join(perms, ", "))
	if readOnly.KeyLabel != "" {
		fmt.Printf("Key label:    %s\n", readOnly.KeyLabel)
	}
	fmt.Printf("IP allowlist: %s\n", yesNo(readOnly.IPRestricted))
	fmt.Printf("Account mode: %s; position mode: %s\n", readOnly.AccountMode, readOnly.PositionMode)
	fmt.Printf("okx-mcp serve:                 %s (%s)\n", acceptedWord(readOnly.Accepted), readOnly.Summary)
	fmt.Printf("okx-mcp serve -enable-trading: %s (%s)\n", acceptedWord(trading.Accepted), trading.Summary)
}

func acceptedWord(ok bool) string {
	if ok {
		return "accepted"
	}
	return "REFUSED"
}

func runStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	dir := configDirFlag(fs)
	demo := demoFlag(fs)
	offline := fs.Bool("offline", false, "only report the recorded key use and estimated expiry, without contacting OKX")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	client, creds, err := accountClientIn(*dir, *demo)
	if err != nil {
		return err
	}
	env := "live"
	if *demo {
		env = "demo trading"
	}
	fmt.Printf("API key:      %s (%s, from the %s)\n", creds.MaskedKey(), env, creds.Source)
	var rec keyuse.Record
	found := false
	store := keyStore(*dir, *demo, creds)
	if store != nil {
		rec, found = store.Load()
	}
	if *offline {
		// Without OKX the permissions are unknown: assume the strictest case.
		return printKeyActivity(keyuse.Assess(rec, found, okx.KeyPermissions{Trade: true}, time.Now()), true)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := client.AccountConfig(ctx)
	if err != nil {
		return fmt.Errorf("permission check: %w", err)
	}
	printPermissions(cfg, *demo)
	trading := okx.EvaluatePermissions(cfg, true, *demo)
	if store != nil {
		_ = printKeyActivity(keyuse.Assess(rec, found, trading, time.Now()), false)
	}
	if !trading.Accepted {
		return errors.New("this key is not accepted; the MCP server will refuse it")
	}
	return nil
}

// printKeyActivity returns an error for a warning when offline, so that a
// scheduled check exits with a nonzero status.
func printKeyActivity(a *okx.KeyActivity, offline bool) error {
	last := "none recorded"
	if a.LastPrivateCall != nil {
		last = a.LastPrivateCall.Format(time.RFC3339)
	}
	fmt.Printf("Last use:     %s (before this check; %s)\n", last, a.Basis)
	switch {
	case a.EstimatedExpiry != nil && offline:
		fmt.Printf("Expiry:       about %s if unused, for a key with Trade and no IP allowlist\n", a.EstimatedExpiry.Format(time.RFC3339))
	case a.EstimatedExpiry != nil:
		fmt.Printf("Expiry:       about %s if unused; this check counts as a new use\n", a.EstimatedExpiry.Format(time.RFC3339))
	case a.Note != "":
		fmt.Printf("Expiry:       %s\n", a.Note)
	}
	if a.Event != "" {
		fmt.Printf("Warning:      %s, check the key on OKX and use it or bind it to an IP address\n", a.Event)
		if offline {
			return errors.New(a.Event)
		}
	}
	return nil
}

func runForget(args []string) error {
	fs := flag.NewFlagSet("forget", flag.ContinueOnError)
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	deleted, err := credentials.Delete(*demo)
	if err != nil {
		return err
	}
	if !deleted {
		fmt.Println("No key was stored in the OS keychain.")
		return nil
	}
	fmt.Println("Deleted the key from the OS keychain. Also delete the API key on OKX if you no longer use it.")
	return nil
}

// readPortfolio reads every account and values it, for terminal commands.
func readPortfolio(ctx context.Context, client *okx.Client) (portfolio.Portfolio, portfolio.Graph, error) {
	if err := checkReadKey(ctx, client); err != nil {
		return portfolio.Portfolio{}, nil, err
	}
	trading, err := client.Balance(ctx)
	if err != nil {
		return portfolio.Portfolio{}, nil, fmt.Errorf("trading account: %w", err)
	}
	funding, err := client.FundingBalances(ctx)
	if err != nil {
		return portfolio.Portfolio{}, nil, fmt.Errorf("funding account: %w", err)
	}
	wallets := []portfolio.Wallet{
		{Name: portfolio.TradingWallet, Balances: portfolio.TradingBalances(trading)},
		{Name: portfolio.FundingWallet, Balances: portfolio.FundingBalances(funding)},
	}
	savings, savingsErr := client.SavingsBalances(ctx)
	if savingsErr == nil {
		wallets = append(wallets, portfolio.Wallet{Name: portfolio.SavingsWallet, Balances: portfolio.SavingsBalances(savings)})
	}
	graph, err := spotGraph(ctx, client)
	if err != nil {
		return portfolio.Portfolio{}, nil, err
	}
	p, err := portfolio.BuildPortfolio(wallets, graph, time.Now().UTC())
	if savingsErr != nil {
		p.Warnings = append(p.Warnings, fmt.Sprintf("Simple Earn Flexible could not be read: %v", savingsErr))
	}
	return p, graph, err
}

func spotGraph(ctx context.Context, client *okx.Client) (portfolio.Graph, error) {
	instruments, err := client.Instruments(ctx, okx.InstSpot)
	if err != nil {
		return nil, fmt.Errorf("spot instruments: %w", err)
	}
	tickers, err := client.Tickers(ctx, okx.InstSpot)
	if err != nil {
		return nil, fmt.Errorf("spot prices: %w", err)
	}
	return portfolio.MakeGraph(instruments, tickers), nil
}

func runSnapshot(args []string) error {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	format := fs.String("format", "both", "output format: json, csv, both")
	outDir := fs.String("out", "./private-exports", "private output directory (0700 on Unix)")
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	client, _, err := accountClient(*demo)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	if err := checkReadKey(ctx, client); err != nil {
		return err
	}
	balance, err := client.Balance(ctx)
	if err != nil {
		return fmt.Errorf("trading account: %w", err)
	}
	graph, err := spotGraph(ctx, client)
	if err != nil {
		return err
	}
	snap, err := portfolio.Build(portfolio.TradingWallet, portfolio.TradingBalances(balance), graph, time.Now().UTC())
	if err != nil {
		return err
	}
	paths, err := export.Save(*outDir, *format, snap)
	if err != nil {
		return fmt.Errorf("export failed: %w", err)
	}
	fmt.Printf("Trading account: %d nonzero assets, valued total %s USDT (estimate)\n", len(snap.Positions), snap.TotalEstimatedUSDT)
	if snap.PartialValuation {
		fmt.Printf("WARNING: incomplete valuation; %d unpriced asset(s): %s\n", len(snap.UnpricedAssets), strings.Join(snap.UnpricedAssets, ", "))
	}
	for _, p := range paths {
		fmt.Printf("Exported: %s\n", p)
	}
	return nil
}
