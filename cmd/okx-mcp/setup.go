package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"golang.org/x/term"

	"okx-mcp/internal/credentials"
	"okx-mcp/internal/okx"
)

const keyInstructions = `Create the API key on OKX (menu labels can vary by region):
  1. Profile > API keys > Create V5 API key. For demo trading, switch to
     Demo trading first (Trade > Demo trading), then open Personal center >
     Demo trading API > Create demo trading API key.
  2. Purpose: API trading. Choose a passphrase and keep it: OKX cannot show
     it again, and the key does not work without it.
  3. Permissions: Read. Add Trade only if this server should place orders
     (and then start it with -enable-trading). Never tick Withdraw: this
     tool refuses keys that have it.
  4. Recommended: bind the key to your IP address. OKX expires keys that have
     Trade permission and no IP after 14 days of inactivity.
  5. Copy the API key, the secret key and the passphrase.
`

const maxSetupAttempts = 3

func runSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	demo := demoFlag(fs)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	p := &prompter{in: os.Stdin, out: os.Stdout}
	fmt.Print(keyInstructions, "\n")
	if *demo {
		fmt.Println("This key is stored for demo trading (okx-mcp serve -demo).")
	}
	fmt.Println("Paste the values here (input is hidden).")
	return verifyAndSave(p, *demo)
}

// verifyAndSave asks OKX what the key may do and stores it unless it can
// withdraw. Typos get a few retries.
func verifyAndSave(p *prompter, demo bool) error {
	var creds credentials.Credentials
	for attempt := 1; ; attempt++ {
		var err error
		if creds.APIKey == "" {
			if creds.APIKey, err = p.secret("API key: "); err != nil {
				return err
			}
		}
		if creds.Secret == "" {
			if creds.Secret, err = p.secret("Secret key: "); err != nil {
				return err
			}
		}
		if creds.Passphrase == "" {
			if creds.Passphrase, err = p.secret("Passphrase: "); err != nil {
				return err
			}
		}
		retry := func(reason error) bool {
			if attempt >= maxSetupAttempts {
				return false
			}
			fmt.Printf("%v\nTry again.\n", reason)
			creds = credentials.Credentials{}
			return true
		}
		if err := creds.Validate(); err != nil {
			if retry(err) {
				continue
			}
			return fmt.Errorf("key not saved: %w", err)
		}

		fmt.Println("Checking the key's permissions with OKX...")
		cfg, err := checkPermissions(creds, demo)
		var apiErr *okx.APIError
		switch {
		case err == nil:
			printPermissions(cfg, demo)
			perms := okx.EvaluatePermissions(cfg, true, demo)
			if !perms.Accepted {
				return fmt.Errorf("key not saved: %s", perms.Summary)
			}
			if perms.Trade {
				fmt.Println("\nThis key can trade. The server refuses it unless started with -enable-trading (or OKX_ENABLE_TRADING=true).")
			}
		case errors.As(err, &apiErr) && apiErr.IsCredentialError():
			if retry(fmt.Errorf("OKX rejected the key: %w", err)) {
				continue
			}
			return fmt.Errorf("key not saved: %w", err)
		case errors.As(err, &apiErr):
			return fmt.Errorf("key not saved: %w", err)
		default:
			fmt.Printf("Could not reach OKX to verify the key: %v\n", err)
			if !p.confirm("Save it anyway? The server checks permissions again before reading any account data. [y/N]: ") {
				return errors.New("key not saved")
			}
		}
		if err := credentials.Save(demo, creds); err != nil {
			return err
		}
		printNextSteps(demo)
		return nil
	}
}

func checkPermissions(creds credentials.Credentials, demo bool) (okx.AccountConfig, error) {
	auth, err := creds.Auth()
	if err != nil {
		return okx.AccountConfig{}, err
	}
	client, err := okx.NewProductionClient(okx.Options{Auth: auth, Demo: demo})
	if err != nil {
		return okx.AccountConfig{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return client.AccountConfig(ctx)
}

func shellQuote(s string) string {
	if strings.ContainsAny(s, " \t'\"$&;|<>()") {
		return `"` + s + `"`
	}
	return s
}

func printNextSteps(demo bool) {
	exe, err := os.Executable()
	if err != nil {
		exe = "okx-mcp"
	}
	serve, name, statusFlag := "serve", "okx", ""
	if demo {
		serve, name, statusFlag = "serve -demo", "okx-demo", " -demo"
	}
	fmt.Printf(`
Saved in the OS keychain. Connect an AI client:

  Claude Code, read-only:
    claude mcp add --scope user --transport stdio %[1]s -- %[2]s %[3]s

  Claude Code, with trading (key needs Trade; limit per order in USDT):
    claude mcp add --scope user --transport stdio %[1]s -- %[2]s %[3]s -enable-trading -max-order-usdt 500

  Codex CLI (~/.codex/config.toml):
    [mcp_servers.%[1]s]
    command = %[4]s
    args = [%[5]s]

Check the key at any time with: okx-mcp status%[6]s
`, name, shellQuote(exe), serve, strconv.Quote(exe), quotedArgs(serve), statusFlag)
}

func quotedArgs(args string) string {
	var out []string
	for _, a := range strings.Fields(args) {
		out = append(out, strconv.Quote(a))
	}
	return strings.Join(out, ", ")
}

type prompter struct {
	in  *os.File
	out io.Writer
}

// line reads one visible line byte by byte, so nothing is buffered away from
// a later hidden read on the same terminal.
func (p *prompter) line(label string) (string, error) {
	fmt.Fprint(p.out, label)
	var b []byte
	buf := make([]byte, 1)
	for {
		n, err := p.in.Read(buf)
		if n == 1 {
			if buf[0] == '\n' {
				break
			}
			if b = append(b, buf[0]); len(b) > 4096 {
				return "", errors.New("input too long")
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) && len(b) > 0 {
				break
			}
			return "", err
		}
	}
	return strings.TrimSpace(string(b)), nil
}

// secret reads without echo. If interrupted, it restores the terminal before
// exiting so the shell is not left with echo turned off.
func (p *prompter) secret(label string) (string, error) {
	fd := int(p.in.Fd())
	if !term.IsTerminal(fd) {
		return p.line(label)
	}
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	go func() {
		if _, ok := <-interrupted; ok {
			_ = term.Restore(fd, state)
			fmt.Fprintln(p.out)
			os.Exit(130)
		}
	}()
	defer func() {
		signal.Stop(interrupted)
		close(interrupted)
	}()
	fmt.Fprint(p.out, label)
	value, err := term.ReadPassword(fd)
	fmt.Fprintln(p.out)
	return strings.TrimSpace(string(value)), err
}

func (p *prompter) confirm(label string) bool {
	answer, err := p.line(label)
	return err == nil && (strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes"))
}
