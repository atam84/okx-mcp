package localdata

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const ConfigEnv = "OKX_CONFIG_DIR"

// ConfigDir never creates directories. The same absolute override can be
// shared by clients launched from different working directories.
func ConfigDir(override string) (string, error) {
	if override == "" {
		override = strings.TrimSpace(os.Getenv(ConfigEnv))
	}
	if override != "" {
		if !filepath.IsAbs(override) {
			return "", fmt.Errorf("configuration directory must be absolute (-config-dir or %s)", ConfigEnv)
		}
		return filepath.Clean(override), nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "okx-mcp"), nil
}

func RiskDir(override string) (string, error) {
	dir, err := ConfigDir(override)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "risk"), nil
}

// MarketCache returns the directory shared by all instruments for this feed.
func MarketCache(feed string, demo bool) (string, error) {
	env := "OKX_" + strings.ToUpper(feed) + "_DIR"
	dir := strings.TrimSpace(os.Getenv(env))
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("set %s for local history: %w", env, err)
		}
		dir = filepath.Join(base, "okx-mcp", feed)
	}
	mode := "live"
	if demo {
		mode = "demo"
	}
	return filepath.Join(dir, mode), nil
}
