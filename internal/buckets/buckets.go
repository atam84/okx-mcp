// Package buckets splits the portfolio into a long-term core and a trading
// part, and measures the trading part's realized P&L week by week.
//
// The split is a local file the user writes with `okx-mcp buckets set`;
// the MCP server only reads it. Each trading asset's P&L is measured from an
// opening position recorded when it joined the trading part, priced at that
// moment, so an old cost basis does not count against new trading.
package buckets

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"okx-mcp/internal/localdata"
)

// EnvFile overrides where the bucket file is kept.
const EnvFile = "OKX_BUCKETS_FILE"

// Stablecoins are the cash of the trading part, and the quote assets whose
// pairs are read for trading P&L.
var Stablecoins = []string{"USDT", "USDC"}

// IsCash reports whether asset is one of the Stablecoins.
func IsCash(asset string) bool { return slices.Contains(Stablecoins, asset) }

// ErrNotConfigured is returned by Load when no bucket file exists yet.
var ErrNotConfigured = errors.New("no core/trading split is configured yet")

// Opening is a trading asset's position when it joined the trading part. Its
// P&L is measured from this quantity at this price.
type Opening struct {
	Since     time.Time `json:"since"`
	Quantity  string    `json:"quantity"`
	PriceUSDT string    `json:"price_usdt"`
}

// Config is the saved split. An asset is in at most one bucket; any asset in
// neither is reported as unassigned.
type Config struct {
	Core    []string `json:"core"`
	Trading []string `json:"trading"`
	// WeeklyTargetUSDT is the realized P&L the user aims for each week.
	WeeklyTargetUSDT string `json:"weekly_target_usdt,omitempty"`
	// Openings has one entry per trading asset.
	Openings map[string]Opening `json:"trading_openings"`
}

// DefaultPath is $OKX_BUCKETS_FILE, or buckets.json in the user config
// directory (okx-mcp/buckets.json).
func DefaultPath() (string, error) { return PathIn("") }

// PathIn keeps the more specific OKX_BUCKETS_FILE override, if present.
func PathIn(dir string) (string, error) {
	if p := strings.TrimSpace(os.Getenv(EnvFile)); p != "" {
		return p, nil
	}
	base, err := localdata.ConfigDir(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "buckets.json"), nil
}

var assetPattern = regexp.MustCompile(`^[\p{Lu}\p{N}]{1,20}$`)

// ParseAssets reads a comma-separated list such as "btc, ETH" into upper-case
// asset symbols, without duplicates.
func ParseAssets(list string) ([]string, error) {
	out := []string{}
	for _, part := range strings.Split(list, ",") {
		a := strings.ToUpper(strings.TrimSpace(part))
		if a == "" {
			continue
		}
		if !assetPattern.MatchString(a) {
			return nil, fmt.Errorf("%q is not an asset symbol such as BTC", part)
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

// Validate checks the lists and that every trading asset has a usable opening.
func (c Config) Validate() error {
	seen := map[string]string{}
	for name, list := range map[string][]string{"core": c.Core, "trading": c.Trading} {
		for _, a := range list {
			if !assetPattern.MatchString(a) {
				return fmt.Errorf("%s: %q is not an asset symbol", name, a)
			}
			if other, ok := seen[a]; ok {
				return fmt.Errorf("%s is in both %s and %s; an asset belongs to one bucket", a, other, name)
			}
			seen[a] = name
		}
	}
	if c.WeeklyTargetUSDT != "" {
		if n, ok := new(big.Rat).SetString(c.WeeklyTargetUSDT); !ok || n.Sign() < 0 {
			return fmt.Errorf("weekly target must be a nonnegative number")
		}
	}
	for _, a := range c.Trading {
		o, ok := c.Openings[a]
		if !ok {
			return fmt.Errorf("trading asset %s has no opening position", a)
		}
		if o.Since.IsZero() {
			return fmt.Errorf("trading asset %s has no opening time", a)
		}
		if n, ok := new(big.Rat).SetString(o.Quantity); !ok || n.Sign() < 0 {
			return fmt.Errorf("trading asset %s has an invalid opening quantity", a)
		}
		if n, ok := new(big.Rat).SetString(o.PriceUSDT); !ok || n.Sign() <= 0 {
			return fmt.Errorf("trading asset %s has an invalid opening price", a)
		}
	}
	for a := range c.Openings {
		if !slices.Contains(c.Trading, a) {
			return fmt.Errorf("opening position for %s, which is not a trading asset", a)
		}
	}
	return nil
}

// Bucket names the bucket asset is in: "core", "trading" or "unassigned".
func (c Config) Bucket(asset string) string {
	switch {
	case slices.Contains(c.Core, asset):
		return "core"
	case slices.Contains(c.Trading, asset):
		return "trading"
	}
	return "unassigned"
}

// Load reads and validates the bucket file. A missing file is ErrNotConfigured.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, ErrNotConfigured
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	if c.Openings == nil {
		c.Openings = map[string]Opening{}
	}
	if err := c.Validate(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Save validates c and replaces the file atomically. The file holds position
// sizes, so it is private to the user: 0600 in a 0700 directory.
func Save(path string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		if st, err := os.Stat(dir); err == nil && st.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("directory %q is accessible to other users; run chmod 700 on it", dir)
		}
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".buckets-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0600); err != nil && runtime.GOOS != "windows" {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
