package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"text/tabwriter"

	"okx-mcp/internal/localdata"
	"okx-mcp/internal/pluginmanager"
)

func pluginsDirFlag(fs *flag.FlagSet) *string {
	return fs.String("plugins-dir", "", "absolute plugin directory (default: $OKX_PLUGINS_DIR or user data directory under okx-mcp/plugins)")
}

func pluginsDir(dir string) (string, error) {
	if dir == "" {
		dir = os.Getenv("OKX_PLUGINS_DIR")
	}
	if dir == "" {
		var base string
		var err error
		switch runtime.GOOS {
		case "windows", "darwin":
			base, err = os.UserConfigDir()
		default:
			base = os.Getenv("XDG_DATA_HOME")
			if !filepath.IsAbs(base) {
				base, err = os.UserHomeDir()
				base = filepath.Join(base, ".local", "share")
			}
		}
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "okx-mcp", "plugins")
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("plugins directory must be absolute")
	}
	return filepath.Clean(dir), nil
}

func pluginAction(sub string) bool {
	switch sub {
	case "list", "scan", "doctor", "install", "info", "help", "validate", "enable", "disable", "test", "run":
		return true
	}
	return false
}

func runPlugins(args []string) error {
	fs := flag.NewFlagSet("plugins", flag.ContinueOnError)
	root := pluginsDirFlag(fs)
	config := configDirFlag(fs)
	asJSON := fs.Bool("json", false, "print machine-readable JSON (run and test always return JSON)")
	from := fs.String("from", "", "install only: absolute parent directory of built plugin packages")
	dry := fs.Bool("dry-run", false, "install only: check packages and show the destination without writing")
	input := fs.String("input", "", "run only: read a JSON data object from FILE or - for stdin")
	dataDir := dataDirFlag(fs)
	newsDB := newsDBFlag(fs)
	demo := demoFlag(fs)
	sub, id := "", ""
	if len(args) > 0 && !helpFlag(args[0]) {
		sub, args = args[0], args[1:]
		if sub != "list" && sub != "scan" && sub != "doctor" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
			id, args = args[0], args[1:]
			if id == "" {
				return errors.New("expected a nonempty plugin id")
			}
		}
	}
	if err := parseActionFlags(fs, args, "plugins "+sub); err != nil {
		return err
	}
	if !pluginAction(sub) {
		return errors.New("unknown plugin action")
	}
	if sub != "list" && sub != "scan" && sub != "doctor" && sub != "install" && id == "" {
		return errors.New("expected a plugin id")
	}
	if (sub == "run") != (*input != "") {
		return errors.New("plugins run requires -input FILE or -input -")
	}
	if sub != "install" && (*from != "" || *dry) {
		return errors.New("-from and -dry-run require plugins install")
	}
	if sub == "install" && *from == "" {
		return errors.New("plugins install requires -from ABSOLUTE_PARENT_DIRECTORY")
	}
	manager, err := localPlugins(*root, *config)
	if err != nil {
		return err
	}
	switch sub {
	case "install":
		installed, err := manager.Install(*from, id, *dry)
		if err != nil {
			return err
		}
		if *asJSON {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"plugins_dir": manager.Dir, "dry_run": *dry, "plugins": installed})
		}
		action := "Installed"
		if *dry {
			action = "Would install"
		}
		var kept, different int
		for _, pkg := range installed {
			switch pkg.Action {
			case "unchanged":
				kept++
				fmt.Printf("Unchanged %s %s (matching manifest and executable)\n", pkg.ID, pkg.Version)
				continue
			case "different":
				different++
				fmt.Printf("Skipped %s (installed %s differs from source %s)\n", pkg.ID, pkg.Version, pkg.SourceVersion)
				continue
			}
			fmt.Printf("%s %s %s -> %s\n", action, pkg.ID, pkg.Version, filepath.Join(manager.Dir, pkg.ID))
		}
		fmt.Printf("%s %d, %d unchanged, %d different (skipped). No plugins executed or approved.\n", action, len(installed)-kept-different, kept, different)
		return nil
	case "enable", "disable":
		if err := manager.SetEnabled(id, sub == "enable"); err != nil {
			return err
		}
		status := "Disabled"
		if sub == "enable" {
			status = "Enabled"
		}
		return pluginStatus(id, status, *asJSON)
	case "test", "run":
		var raw []byte
		if sub == "run" {
			raw, err = readPluginInput(*input)
			if err != nil {
				return err
			}
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		supplier, done, err := pluginSupplier(*dataDir, *newsDB, *demo)
		if err != nil {
			return err
		}
		defer done()
		manager.Data = supplier
		var result json.RawMessage
		if sub == "test" {
			result, err = manager.Test(ctx, id)
		} else {
			result, err = manager.Run(ctx, id, raw)
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	catalog, err := manager.Catalog()
	if err != nil {
		return err
	}
	if id != "" {
		found, err := catalog.Find(id)
		if err != nil {
			return err
		}
		if sub == "validate" {
			if err := found.Validate(); err != nil {
				return err
			}
			return pluginStatus(id, "Valid", *asJSON)
		}
		if !*asJSON {
			return printPluginInfo(found)
		}
		return json.NewEncoder(os.Stdout).Encode(struct {
			pluginmanager.Entry
			Details *pluginmanager.Manifest `json:"manifest"`
		}{found, found.Manifest})
	}
	failed := false
	if sub == "doctor" {
		for i := range catalog.Plugins {
			e := &catalog.Plugins[i]
			if err := e.Validate(); err != nil {
				e.Status, e.Reason = "Invalid", err.Error()
				failed = true
			}
		}
	}
	if err := printPlugins(catalog, manager.Dir, *asJSON); err != nil {
		return err
	}
	if failed {
		return errors.New("plugin diagnostics failed")
	}
	return nil
}

func pluginStatus(id, status string, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"id": id, "status": status})
	}
	fmt.Printf("%s  %s\n", id, status)
	return nil
}

func printPlugins(catalog pluginmanager.Catalog, dir string, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(catalog)
	}
	fmt.Printf("okx-mcp %s  |  Plugin protocol %s  |  %s\n", catalog.CoreVersion, catalog.Protocol, catalog.Platform)
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "PLUGIN\tVERSION\tLANGUAGE\tCOMPATIBILITY\tSTATUS\tREASON")
	for _, e := range catalog.Plugins {
		if e.ID == "" {
			e.ID, e.Version, e.Language = fmt.Sprintf("%q", e.Directory), "-", "-"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", e.ID, e.Version, e.Language, e.Compatibility, e.Status, e.Reason)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	fmt.Printf("%d discovered in %q\n", len(catalog.Plugins), dir)
	return nil
}

// Quote free-form manifest text and encode schemas as JSON for the terminal.
func printPluginInfo(e pluginmanager.Entry) error {
	m := e.Manifest
	fmt.Printf("%s %s (%s)  |  %s  |  %s\n", e.ID, e.Version, e.Language, e.Compatibility, e.Status)
	if e.Reason != "" {
		fmt.Println(e.Reason)
	}
	fmt.Printf("Name         %q\nDescription  %q\n", m.Name, m.Description)
	fmt.Printf("Core         >=%s and <%s\nPlatform     %s\nProtocol     %s\n", m.CoreMin, m.CoreMax, m.Platform, m.Protocol)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	for _, section := range []struct {
		label string
		value map[string]any
	}{{"Example input", m.Example}, {"Input schema", m.InputSchema}, {"Output schema", m.OutputSchema}} {
		fmt.Println(section.label)
		if err := enc.Encode(section.value); err != nil {
			return err
		}
	}
	return nil
}

func readPluginInput(path string) ([]byte, error) {
	f := os.Stdin
	if path != "-" {
		var err error
		f, err = os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
	}
	return io.ReadAll(io.LimitReader(f, pluginmanager.MaxInput+1))
}

func localPlugins(root, config string) (pluginmanager.Manager, error) {
	dir, err := pluginsDir(root)
	if err != nil {
		return pluginmanager.Manager{}, err
	}
	base, err := localdata.ConfigDir(config)
	if err != nil {
		return pluginmanager.Manager{}, err
	}
	return pluginmanager.Manager{Dir: dir, Core: version, Policy: filepath.Join(base, "plugins.json")}, nil
}
