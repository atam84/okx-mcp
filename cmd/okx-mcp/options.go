package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"

	"okx-mcp/internal/datastore"
)

const envFile = "OKX_CONFIG_FILE"

// Keep positional actions out of the file. Only expose options the user could
// supply to that specific command. Never accept credentials or inline keys.
var optionTypes = map[string]map[string]string{
	"common":          fields("config-dir plugins-dir news-db data-dir", "demo", "", ""),
	"serve":           fields("config-dir plugins-dir news-db data-dir max-risk-usdt max-order-usdt budgets", "demo hide-amounts enable-trading enable-watch-write", "max-leverage max-drawdown-bps", ""),
	"config":          fields("config-dir plugins-dir news-db data-dir", "demo json", "", ""),
	"news":            fields("news-db source asset query input pair out file", "", "pages count limit days since-ms published-since-ms published-before-ms as-of-ms", "watch"),
	"mobile":          fields("listen cert key token-file", "", "", ""),
	"scan":            fields("pairs size-usdt min-volume-usdt max-spread-bps", "demo", "count", "interval"),
	"books":           fields("instrument record replay analyze-usdt", "demo", "depth updates", ""),
	"alerts":          fields("rules state replay", "bell", "count", "interval"),
	"archive":         fields("file market since", "demo show", "", ""),
	"automate":        fields("journal input", "", "count", "watch"),
	"backtest":        fields("input dashboard", "", "", ""),
	"backtest ladder": fields("data-dir instrument timeframe as-of steps capital-usdt core-pct start-from coin-pct buyback stop-pct maker-bps taker-bps", "demo offline json", "days tiers", ""),
	"paper":           fields("input journal", "", "", ""),
	"dashboard":       fields("out input equity alerts", "demo account", "", ""),
	"equity":          fields("file input svg", "demo record", "", ""),
	"snapshot":        fields("format out", "demo", "", ""),
	"buckets show":    fields("file config-dir", "", "", ""),
	"buckets set":     fields("file core trading weekly-target config-dir", "demo restart", "", ""),
	"plugins":         fields("config-dir plugins-dir data-dir news-db", "json demo", "", ""),
	"plugins install": fields("from", "dry-run", "", ""),
	"plugins run":     fields("input", "", "", ""),
	"setup":           fields("", "demo", "", ""),
	"status":          fields("config-dir", "demo offline", "", ""),
	"forget":          fields("", "demo", "", ""),
	"risk":            fields("config-dir", "demo offline", "max-drawdown-bps", ""),
	"journal":         fields("config-dir data-dir tag strategy instrument state since until file", "demo detail offline", "limit", ""),
	"reconcile":       fields("config-dir data-dir file fills-since", "demo fix-journal", "", ""),
	"value":           fields("config-dir data-dir by since until file", "demo offline", "limit", ""),
	"daemon":          fields("data-dir news-db instruments timeframes news-source retention config-dir plugins-dir", "demo tickers indicators", "", "interval news-interval watch-interval"),
	"watch":           fields("data-dir news-db retention config-dir plugins-dir", "demo", "limit top", "interval poll blind-after"),
	"indicators":      fields("data-dir instrument timeframe since until out", "demo offline current json", "limit", ""),
	"data":            fields("data-dir instrument timeframe since until format out legacy-dir retention", "demo", "days limit", ""),
}

func fields(str, boolean, integer, duration string) map[string]string {
	result := map[string]string{}
	for kind, list := range map[string]string{"string": str, "boolean": boolean, "integer": integer, "duration": duration} {
		for _, name := range strings.Fields(list) {
			result[name] = kind
		}
	}
	return result
}

type options map[string]map[string]any

func loadOptions(path string) (options, error) {
	const limit = 1 << 20
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("expected regular config file up to 1 MiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	var cfg options
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if len(raw) > limit || !plugin.ValidObject(raw, true) || dec.Decode(&cfg) != nil {
		return nil, errors.New("invalid JSON configuration, expected unique command sections")
	}
	for section, values := range cfg {
		allowed, ok := optionTypes[section]
		if !ok || values == nil {
			return nil, fmt.Errorf("invalid configuration section %q", section)
		}
		for name, v := range values {
			kind, ok := allowed[name]
			if !ok {
				return nil, fmt.Errorf("unknown option %q for %q", name, section)
			}
			valid := false
			switch kind {
			case "string":
				s, ok := v.(string)
				valid = ok && !strings.ContainsRune(s, 0)
				switch name {
				case "config-dir", "plugins-dir", "news-db", "data-dir", "legacy-dir":
					valid = valid && (s == "" || filepath.IsAbs(s))
				case "from":
					// Only resolve this explicit prefix. Never interpolate arbitrary environment variables.
					if suffix, found := strings.CutPrefix(s, "${PWD}/"); found {
						s, err = filepath.Abs(suffix)
						if err != nil {
							return nil, err
						}
						values[name] = s
					}
					valid = valid && filepath.IsAbs(s)
				}
			case "boolean":
				_, valid = v.(bool)
			case "integer":
				n, ok := v.(json.Number)
				_, err := strconv.Atoi(n.String())
				valid = ok && err == nil
			case "duration":
				s, ok := v.(string)
				_, err := time.ParseDuration(s)
				valid = ok && err == nil
			}
			if !valid {
				return nil, fmt.Errorf("invalid %s for %s.%s", kind, section, name)
			}
		}
	}
	return cfg, nil
}

func applyOptions(fs *flag.FlagSet, action, path string) error {
	if path == "" {
		return nil
	}
	cfg, err := loadOptions(path)
	if err != nil {
		return err
	}
	supplied := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { supplied[f.Name] = true })
	env := map[string]string{"news-db": "OKX_NEWS_DB", "demo": envDemo, "enable-trading": envTrading, "hide-amounts": envHideAmounts, "max-order-usdt": envMaxOrder, "config-dir": "OKX_CONFIG_DIR", "plugins-dir": "OKX_PLUGINS_DIR", "data-dir": datastore.Env}
	if strings.HasPrefix(fs.Name(), "buckets ") {
		env["file"] = "OKX_BUCKETS_FILE"
	}
	for key, name := range env {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" && !(key == "max-order-usdt" && strings.HasPrefix(v, "${")) {
			supplied[key] = true
		}
	}
	for _, section := range []string{"common", fs.Name(), action} {
		for name, v := range cfg[section] {
			if supplied[name] || section == "common" && fs.Lookup(name) == nil {
				continue
			}
			if err := fs.Set(name, fmt.Sprint(v)); err != nil {
				return fmt.Errorf("cannot apply %s.%s", section, name)
			}
		}
	}
	return nil
}
