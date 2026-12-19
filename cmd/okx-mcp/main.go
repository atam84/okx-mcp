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
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/credentials"
	"okx-mcp/internal/export"
	"okx-mcp/internal/mcpserver"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const (
	envHideAmounts = "OKX_HIDE_AMOUNTS"
	envDemo        = "OKX_DEMO"
	envTrading     = "OKX_ENABLE_TRADING"
	envMaxOrder    = "OKX_MAX_ORDER_USDT"
)

const usage = `okx-mcp %s: OKX account server for MCP clients, read-only unless trading is enabled

Usage:
  okx-mcp setup [-demo]
        Store an OKX API key in the OS keychain after checking its permissions.
  okx-mcp status [-demo]
        Show which key is configured and check its permissions again.
  okx-mcp mobile -listen PRIVATE_IP:PORT -cert FILE -key FILE -token-file FILE
        Serve four public market tools over authenticated private HTTPS.
  okx-mcp serve [-demo] [-enable-trading] [-max-order-usdt N] [-max-leverage N] [-max-drawdown-bps N] [-max-risk-usdt N] [-skills-dir DIR] [-hide-amounts]
        Run the MCP server on stdin/stdout (MCP clients start this). Without
        -enable-trading it has no order tools and refuses keys that can trade.
  okx-mcp dashboard -out FILE (-input FILE | -account [-demo]) [-equity FILE] [-alerts FILE]
        Write a standalone local HTML view of portfolio, positions, performance and alerts.
  okx-mcp equity -file FILE [-record [-demo] | -input FILE] [-svg FILE]
        Track Trading equity in USD and separate external flows from performance.
  okx-mcp archive -file FILE [-market SPOT] [-since YYYY-MM-DD] [-demo] [-show]
        Sync fills with a read-only key or show the local archive offline.
  okx-mcp snapshot [-format json|csv|both] [-out DIR]
        Export the Trading account balances to private local files.
  okx-mcp books -instrument BTC-USDT [-demo] [-depth N] [-updates N] [-record FILE | -replay FILE [-analyze-usdt N]]
        Stream public Spot books as JSON lines, optionally recording or replaying offline.
  okx-mcp alerts -rules FILE -state FILE [-replay FILE | -interval 1m -count N] [-bell]
        Notify locally when public Spot last prices cross thresholds.
  okx-mcp scan -pairs BTC-USDT,ETH-USDT [-interval 1m] [-count 0] [-size-usdt 500] [-min-volume-usdt 50000000] [-max-spread-bps 2]
        Watch public Spot liquidity, printing a JSON line on each state change.
  okx-mcp automate -input FILE [-watch 1m -count N] [-journal FILE]
        Simulate scheduled Spot decisions on recorded or public quotes, without keys.
  okx-mcp backtest -input FILE|- [-dashboard FILE]
        Run an offline Spot strategy against chronological market events.
  okx-mcp paper -journal DIR [-input FILE|-]
        Replay a fictional Spot portfolio, optionally committing a local event batch.
  okx-mcp buckets show
  okx-mcp buckets set [-core LIST] [-trading LIST] [-weekly-target USDT] [-restart]
        Split the portfolio into long-term (core) and trading buckets; the
        get_buckets tool reports the trading bucket's weekly P&L.
  okx-mcp forget [-demo]
        Delete the stored key from the OS keychain.
  okx-mcp version

-demo uses OKX demo trading (simulated funds) with a separate demo API key.

Environment (takes precedence over the keychain and flag defaults when set):
  OKX_API_KEY            API key
  OKX_API_SECRET         secret key
  OKX_API_PASSPHRASE     passphrase chosen when the key was created
  OKX_DEMO               "true" for OKX demo trading
  OKX_ENABLE_TRADING     "true" to add the order tools (the key needs Trade)
  OKX_MAX_ORDER_USDT     per-order value limit for trading (default ` + mcpserver.DefaultMaxOrderUSDT + `)
  OKX_HIDE_AMOUNTS       "true" to hide quantities and values from the model
  OKX_BUCKETS_FILE       where the core/trading split is kept
  OKX_CANDLES_DIR        local directory for confirmed public Spot candles
  OKX_BOOKS_DIR          local directory for the latest public MCP book captures
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"mobile": runMobile, "serve": runServe, "setup": runSetup, "status": runStatus, "snapshot": runSnapshot, "archive": runArchive, "equity": runEquity, "dashboard": runDashboard,
		"forget": runForget, "buckets": runBuckets, "books": runBooks, "scan": runScan, "alerts": runAlerts, "paper": runPaper, "backtest": runBacktest, "automate": runAutomate,
	}
	switch name := os.Args[1]; name {
	case "version", "-version", "--version":
		fmt.Println(version)
	case "help", "-h", "-help", "--help":
		fmt.Printf(usage, version)
	default:
		run, ok := commands[name]
		if !ok {
			fmt.Fprintf(os.Stderr, "unknown command %q\n\n"+usage, name, version)
			os.Exit(2)
		}
		if err := run(os.Args[2:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				os.Exit(2)
			}
			fmt.Fprintf(os.Stderr, "Error: %s\n", err)
			os.Exit(1)
		}
	}
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return nil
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
	creds, err := credentials.Load(demo)
	if err != nil {
		return nil, creds, err
	}
	auth, err := creds.Auth()
	if err != nil {
		return nil, creds, err
	}
	client, err := okx.NewProductionClient(okx.Options{Auth: auth, Demo: demo})
	return client, creds, err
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
	hide := fs.Bool("hide-amounts", envBool(envHideAmounts), "hide quantities, values and totals; keep prices and allocation percentages")
	demo := demoFlag(fs)
	trading := fs.Bool("enable-trading", envBool(envTrading), "add the order tools; the API key then needs Trade permission")
	skillsDir := fs.String("skills-dir", "", "trusted absolute checkout with a Python .venv for local offline analysis")
	risk := fs.String("max-risk-usdt", mcpserver.DefaultRiskUSDT, "maximum planned loss per entry or batch, USDT")
	drawdown := fs.Int("max-drawdown-bps", mcpserver.DefaultDrawdownBps, "suspend new exposure at this equity drawdown in basis points")
	leverage := fs.Int("max-leverage", 0, "allow isolated linear swap leverage changes up to N, requires -enable-trading")
	maxOrderDefault := strings.TrimSpace(os.Getenv(envMaxOrder))
	if maxOrderDefault == "" || strings.HasPrefix(maxOrderDefault, "${") {
		maxOrderDefault = mcpserver.DefaultMaxOrderUSDT
	}
	maxOrder := fs.String("max-order-usdt", maxOrderDefault, "largest estimated value of one order that can open or add to a position, in USDT")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *skillsDir != "" {
		if err := mcpserver.CheckSkillsDir(*skillsDir); err != nil {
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
	if credErr != nil {
		logger.Printf("account tools disabled: %v", credErr)
	} else {
		logger.Printf("using key %s from the %s (%s)", creds.MaskedKey(), creds.Source, mode)
	}
	client, err := okx.NewProductionClient(okx.Options{Auth: auth, Demo: *demo, Trading: *trading, MaxLeverage: *leverage})
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := mcpserver.New(client, mcpserver.Options{Version: version, HideAmounts: *hide, CredentialsErr: credErr,
		Trading: *trading, MaxLeverage: *leverage, SkillsDir: *skillsDir, MaxRiskUSDT: capRisk, MaxDrawdownBps: *drawdown, MaxOrderUSDT: limit, Demo: *demo})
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
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	client, creds, err := accountClient(*demo)
	if err != nil {
		return err
	}
	env := "live"
	if *demo {
		env = "demo trading"
	}
	fmt.Printf("API key:      %s (%s, from the %s)\n", creds.MaskedKey(), env, creds.Source)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cfg, err := client.AccountConfig(ctx)
	if err != nil {
		return fmt.Errorf("permission check: %w", err)
	}
	printPermissions(cfg, *demo)
	if trading := okx.EvaluatePermissions(cfg, true, *demo); !trading.Accepted {
		return errors.New("this key is not accepted; the MCP server will refuse it")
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
