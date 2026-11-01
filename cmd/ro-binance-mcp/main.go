// Command ro-binance-mcp is a local MCP server that gives AI clients
// read-only access to the user's Binance portfolio.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"ro-binance-mcp/internal/binance"
	"ro-binance-mcp/internal/credentials"
	"ro-binance-mcp/internal/export"
	"ro-binance-mcp/internal/mcpserver"
	"ro-binance-mcp/internal/portfolio"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const envHideAmounts = "RO_BINANCE_HIDE_AMOUNTS"

const usage = `ro-binance-mcp %s: read-only Binance portfolio server for MCP clients

Usage:
  ro-binance-mcp setup [-type ed25519|hmac] [-private-key-file PATH]
        Store an API key in the OS keychain after checking that it is read-only.
  ro-binance-mcp status
        Show which key is configured and check its permissions again.
  ro-binance-mcp serve [-hide-amounts]
        Run the MCP server on stdin/stdout (MCP clients start this).
  ro-binance-mcp keygen [-out DIR]
        Write a new Ed25519 key pair to files, for clients configured with
        BINANCE_PRIVATE_KEY_FILE instead of the keychain.
  ro-binance-mcp snapshot [-format json|csv|both] [-out DIR]
        Export Spot balances to private local files.
  ro-binance-mcp buckets show
  ro-binance-mcp buckets set [-core LIST] [-trading LIST] [-weekly-target USDT] [-restart]
        Split the portfolio into long-term (core) and trading buckets; the
        get_buckets tool reports the trading bucket's weekly P&L.
  ro-binance-mcp forget
        Delete the stored key from the OS keychain.
  ro-binance-mcp version

Environment (takes precedence over the keychain when set):
  BINANCE_API_KEY            API key
  BINANCE_PRIVATE_KEY_FILE   Ed25519 private key file (PKCS#8 PEM, chmod 600)
  BINANCE_API_SECRET         HMAC secret key (legacy keys)
  RO_BINANCE_HIDE_AMOUNTS    "true" to hide quantities and values from the model
  RO_BINANCE_BUCKETS_FILE    where the core/trading split is kept
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, usage, version)
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"serve": runServe, "setup": runSetup, "status": runStatus, "keygen": runKeygen,
		"snapshot": runSnapshot, "forget": runForget, "buckets": runBuckets,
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

func accountClient() (*binance.Client, credentials.Credentials, error) {
	creds, err := credentials.Load()
	if err != nil {
		return nil, creds, err
	}
	auth, err := creds.Auth()
	if err != nil {
		return nil, creds, err
	}
	client, err := binance.NewProductionClient(auth)
	return client, creds, err
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	hide := fs.Bool("hide-amounts", envBool(envHideAmounts), "hide quantities, values and totals; keep prices and allocation percentages")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	// stdout carries MCP messages, so diagnostics go to stderr only.
	logger := log.New(os.Stderr, "ro-binance-mcp: ", 0)

	var auth *binance.Auth
	creds, credErr := credentials.Load()
	if credErr == nil {
		auth, credErr = creds.Auth()
	}
	if credErr != nil {
		logger.Printf("account tools disabled: %v", credErr)
	} else {
		logger.Printf("using %s key %s from the %s", creds.Type, creds.MaskedKey(), creds.Source)
	}
	client, err := binance.NewProductionClient(auth)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server := mcpserver.New(client, mcpserver.Options{Version: version, HideAmounts: *hide, CredentialsErr: credErr})
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func printPermissions(perms binance.KeyPermissions) {
	verdict := "NOT accepted"
	if perms.ReadOnly {
		verdict = "read-only (accepted)"
	}
	fmt.Printf("Permissions: %s\n", verdict)
	fmt.Printf("IP allowlist: %t\n", perms.IPRestricted)
	if perms.KeyCreatedAt != "" {
		fmt.Printf("Created:     %s\n", perms.KeyCreatedAt)
	}
	fmt.Printf("Summary:     %s\n", perms.Summary)
}

func runStatus(args []string) error {
	if err := parseFlags(flag.NewFlagSet("status", flag.ContinueOnError), args); err != nil {
		return err
	}
	client, creds, err := accountClient()
	if err != nil {
		return err
	}
	fmt.Printf("API key:     %s (%s, from the %s)\n", creds.MaskedKey(), creds.Type, creds.Source)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	perms, err := client.APIRestrictions(ctx)
	if err != nil {
		return fmt.Errorf("permission check: %w", err)
	}
	printPermissions(perms)
	if creds.Type == binance.KeyTypeEd25519 {
		if public, err := binance.Ed25519PublicKeyPEM([]byte(creds.PrivateKeyPEM)); err == nil {
			fmt.Printf("\nPublic key registered on Binance:\n%s", public)
		}
	} else {
		fmt.Println("\nNote: Binance has deprecated HMAC keys; consider `ro-binance-mcp setup -type ed25519`.")
	}
	if !perms.ReadOnly {
		return errors.New("this key is not accepted; the MCP server will refuse to read account data")
	}
	return nil
}

func runForget(args []string) error {
	if err := parseFlags(flag.NewFlagSet("forget", flag.ContinueOnError), args); err != nil {
		return err
	}
	deleted, err := credentials.Delete()
	if err != nil {
		return err
	}
	if !deleted {
		fmt.Println("No key was stored in the OS keychain.")
		return nil
	}
	fmt.Println("Deleted the key from the OS keychain. Also delete the API key on Binance if you no longer use it.")
	return nil
}

func runKeygen(args []string) error {
	fs := flag.NewFlagSet("keygen", flag.ContinueOnError)
	out := fs.String("out", "", "directory for the key files (default: your user config directory)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	dir := *out
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(base, "ro-binance-mcp")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	privatePEM, err := binance.GenerateEd25519Key()
	if err != nil {
		return err
	}
	publicPEM, err := binance.Ed25519PublicKeyPEM(privatePEM)
	if err != nil {
		return err
	}
	privatePath, err := filepath.Abs(filepath.Join(dir, "ed25519-private.pem"))
	if err != nil {
		return err
	}
	publicPath := filepath.Join(filepath.Dir(privatePath), "ed25519-public.pem")
	if err := writeNewFile(privatePath, privatePEM, 0600); err != nil {
		return err
	}
	if err := writeNewFile(publicPath, publicPEM, 0644); err != nil {
		return err
	}
	fmt.Printf("Private key: %s (keep it private; never share it)\nPublic key:  %s\n\n", privatePath, publicPath)
	fmt.Print(registerInstructions, "\n", string(publicPEM), "\n")
	fmt.Printf("Then configure your MCP client with:\n  %s=<the API key Binance shows>\n  %s=%s\n",
		credentials.EnvAPIKey, credentials.EnvPrivateKeyFile, privatePath)
	return nil
}

// writeNewFile refuses to overwrite, so an existing key is never lost.
func writeNewFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists; move it away or choose another -out directory", path)
		}
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}

func runSnapshot(args []string) error {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	format := fs.String("format", "both", "output format: json, csv, both")
	outDir := fs.String("out", "./private-exports", "private output directory (0700 on Unix)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	client, _, err := accountClient()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	perms, err := client.APIRestrictions(ctx)
	if err != nil {
		return fmt.Errorf("permission check: %w", err)
	}
	if !perms.ReadOnly {
		return fmt.Errorf("refusing to read account data: %s", perms.Summary)
	}
	account, err := client.SpotAccount(ctx)
	if err != nil {
		return fmt.Errorf("Spot balance retrieval: %w", err)
	}
	symbols, err := client.Symbols(ctx)
	if err != nil {
		return fmt.Errorf("trading pairs retrieval: %w", err)
	}
	tickers, err := client.Prices(ctx)
	if err != nil {
		return fmt.Errorf("ticker retrieval: %w", err)
	}
	snap, err := portfolio.Build("spot", account.Balances, portfolio.MakeGraph(symbols.Symbols, tickers), time.Now().UTC())
	if err != nil {
		return err
	}
	paths, err := export.Save(*outDir, *format, snap)
	if err != nil {
		return fmt.Errorf("export failed: %w", err)
	}
	fmt.Printf("Spot portfolio: %d nonzero assets, valued total %s USDT (estimate)\n", len(snap.Positions), snap.TotalEstimatedUSDT)
	if snap.PartialValuation {
		fmt.Printf("WARNING: incomplete valuation; %d unpriced asset(s): %s\n", len(snap.UnpricedAssets), strings.Join(snap.UnpricedAssets, ", "))
	}
	for _, p := range paths {
		fmt.Printf("Exported: %s\n", p)
	}
	return nil
}
