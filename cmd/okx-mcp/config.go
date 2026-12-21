package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	exampleconfig "okx-mcp/examples/config"
	"okx-mcp/internal/buckets"
	"okx-mcp/internal/credentials"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/localdata"
	"okx-mcp/internal/news"
)

func dataDirFlag(fs *flag.FlagSet) *string {
	return fs.String("data-dir", "", "absolute directory of the local data store, live.db and demo.db (default: $OKX_DATA_DIR or the user data directory under okx-mcp/data)")
}

func configDirFlag(fs *flag.FlagSet) *string {
	return fs.String("config-dir", "", "absolute directory for buckets, risk state and plugin approvals (default: $OKX_CONFIG_DIR or the OS config directory under okx-mcp)")
}

type settingsPaths struct {
	Dir     string `json:"config_dir"`
	Buckets string `json:"buckets_file"`
	Risk    string `json:"risk_dir"`
}

func settings(dir string) (settingsPaths, error) {
	root, err := localdata.ConfigDir(dir)
	if err != nil {
		return settingsPaths{}, err
	}
	file, err := buckets.PathIn(root)
	if err != nil {
		return settingsPaths{}, err
	}
	risk, err := localdata.RiskDir(root)
	if err != nil {
		return settingsPaths{}, err
	}
	return settingsPaths{root, file, risk}, nil
}

func serverPaths(dir string) (settingsPaths, error) {
	// Default resolution stays lazy for stdio clients without a home directory.
	if dir == "" && strings.TrimSpace(os.Getenv(localdata.ConfigEnv)) == "" {
		return settingsPaths{}, nil
	}
	return settings(dir)
}

type locations struct {
	settingsPaths
	NewsDB       string `json:"news_db"`
	DataStore    string `json:"data_store"`
	OptionsFile  string `json:"config_file,omitempty"`
	Executable   string `json:"executable"`
	Plugins      string `json:"plugins_dir"`
	PluginPolicy string `json:"plugins_file"`
	Books        string `json:"books_dir"`
	Candles      string `json:"candles_dir"`
	Keychain     string `json:"keychain_entry"`
	Codex        string `json:"codex_config"`
	Claude       string `json:"claude_config"`
}

// These are conventional client locations, not a scan of MCP registrations.
func configPaths(dir string, demo bool, pluginRoot string) (locations, error) {
	var result locations
	var err error
	result.settingsPaths, err = settings(dir)
	if err != nil {
		return result, err
	}
	result.PluginPolicy = filepath.Join(result.Dir, "plugins.json")
	result.Plugins, err = pluginsDir(pluginRoot)
	if err != nil {
		return result, err
	}
	result.Executable, err = os.Executable()
	if err != nil {
		return result, err
	}
	result.Books, err = localdata.MarketCache("books", demo)
	if err != nil {
		return result, err
	}
	result.Candles, err = localdata.MarketCache("candles", demo)
	if err != nil {
		return result, err
	}
	result.Keychain = credentials.KeychainEntry(demo)
	home, err := os.UserHomeDir()
	if err != nil {
		return result, err
	}
	codex := os.Getenv("CODEX_HOME")
	if codex == "" {
		codex = filepath.Join(home, ".codex")
	}
	result.Codex = filepath.Join(codex, "config.toml")
	result.Claude = filepath.Join(home, ".claude.json")
	return result, nil
}

func runConfig(args []string) error {
	if len(args) > 0 && (args[0] == "example" || args[0] == "options") {
		if len(args) != 1 {
			return errors.New("config example and options take no arguments")
		}
		if args[0] == "example" {
			_, err := fmt.Print(exampleconfig.Example)
			return err
		}
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(optionTypes)
	}
	validate := len(args) > 0 && args[0] == "validate"
	if validate || len(args) > 0 && args[0] == "paths" {
		args = args[1:]
	}
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	dir := configDirFlag(fs)
	pluginRoot := pluginsDirFlag(fs)
	newsDB := newsDBFlag(fs)
	dataDir := dataDirFlag(fs)
	demo := fs.Bool("demo", envBool(envDemo), "show demo cache paths and keychain entry")
	asJSON := fs.Bool("json", false, "print the paths as JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	file := fs.Lookup("config").Value.String()
	if file != "" {
		abs, err := filepath.Abs(file)
		if err != nil {
			return err
		}
		file = abs
	}
	if validate {
		if file == "" {
			return errors.New("config validate requires -config FILE or OKX_CONFIG_FILE")
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"config_file": file, "valid": true})
		}
		fmt.Println("Valid configuration keys and types:", file)
		return nil
	}
	p, err := configPaths(*dir, *demo, *pluginRoot)
	p.OptionsFile = file
	if err == nil {
		p.NewsDB, err = news.Path(*newsDB)
	}
	if err == nil {
		var root string
		root, err = datastore.Dir(*dataDir)
		p.DataStore = datastore.Path(root, *demo)
	}
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(os.Stdout).Encode(p)
	}
	if file != "" {
		fmt.Println("Options file   ", file)
	}
	fmt.Println("News database  ", p.NewsDB)
	fmt.Println("Data store     ", p.DataStore)
	fmt.Printf(`Executable      %s
Config dir      %s
Plugins dir     %s
Plugin policy   %s
Buckets file    %s
Risk state      %s
Order books     %s
Legacy candles  %s
OS keychain     %s (credentials in the environment take precedence)

Client configuration (conventional paths)
Codex           %s
Claude Code     %s

Paths may not exist yet. No credentials were read.
`, p.Executable, p.Dir, p.Plugins, p.PluginPolicy, p.Buckets, p.Risk, p.Books, p.Candles, p.Keychain, p.Codex, p.Claude)
	return nil
}
