package mcpserver

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"okx-mcp/internal/pluginmanager"
)

// Build with the checkout, then start the actual server in an unrelated
// empty directory with only a temporary configuration and plugin store.
func TestSkillDistributionStdio(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the core and 13 independent plugins")
	}
	for _, tool := range []string{"bash", "sed", "sha256sum"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("scripts/build-plugin.sh needs %s", tool)
		}
	}
	var catalog []skillSpec
	if err := json.Unmarshal(skillCatalog, &catalog); err != nil || len(catalog) != 13 {
		t.Fatal("catalog", err)
	}
	root := t.TempDir()
	work := t.TempDir()
	dir := filepath.Join(root, "plugins")
	bin := filepath.Join(root, "okx-mcp")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", bin, "../../cmd/okx-mcp").CombinedOutput(); err != nil {
		t.Fatalf("core build: %v %s", err, out)
	}
	command := func(args ...string) *exec.Cmd {
		c := exec.CommandContext(t.Context(), bin, args...)
		c.Dir = work
		// An incomplete dummy environment credential prevents keychain lookup.
		c.Env = []string{"HOME=" + root, "PATH=" + work, "OKX_CONFIG_DIR=" + filepath.Join(root, "config"), "OKX_PLUGINS_DIR=" + dir, "OKX_API_KEY=incomplete-offline"}
		return c
	}
	cli := func(args ...string) string {
		t.Helper()
		out, err := command(args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v %s", args, err, out)
		}
		return string(out)
	}
	if help := cli("help", "serve"); strings.Contains(help, "-skills-dir") || !strings.Contains(help, "approved plugins") || !strings.Contains(help, "-plugins-dir") {
		t.Fatal(help)
	}
	connectServer := func() *mcp.ClientSession {
		t.Helper()
		c := mcp.NewClient(&mcp.Implementation{Name: "offline-test", Version: "1"}, nil)
		session, err := c.Connect(t.Context(), &mcp.CommandTransport{Command: command("serve", "-enable-trading=false")}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	checkList := func(session *mcp.ClientSession, want bool) {
		t.Helper()
		list, msg := call[skillList](t, session, "list_skills", nil)
		if msg != "" || list.Configured != want || !reflect.DeepEqual(list.Skills, catalog) {
			t.Fatal("skill catalog mismatch", msg, list.Configured)
		}
	}
	func() {
		core := connectServer()
		defer core.Close()
		checkList(core, false)
		if list, msg := call[pluginmanager.Catalog](t, core, "list_plugins", nil); msg != "" || len(list.Plugins) != 0 {
			t.Fatal("unexpected plugin", msg)
		}
		if _, msg := call[skillOutput](t, core, "run_skill", map[string]any{"name": catalog[0].Name, "data": catalog[0].Example}); msg == "" {
			t.Fatal("core ran missing plugin")
		}
	}()
	for _, s := range catalog {
		cmd := exec.CommandContext(t.Context(), "bash", "../../scripts/build-plugin.sh", s.Name, dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v %s", s.Name, err, out)
		}
		license, err := os.ReadFile(filepath.Join(dir, s.Name, "LICENSE"))
		if err != nil {
			t.Fatal(err)
		}
		group := "skills"
		if _, err := os.Stat(filepath.Join("../..", group, s.Name)); os.IsNotExist(err) {
			group = "strategies"
		}
		checkPluginLicense(t, group, s.Name, string(license))
		cli("plugins", "validate", s.Name)
		cli("plugins", "enable", s.Name)
	}
	cli("plugins", "doctor")
	session := connectServer()
	defer session.Close()
	checkList(session, true)
	for _, s := range catalog {
		t.Run(s.Name, func(t *testing.T) {
			info, msg := call[pluginmanager.Manifest](t, session, "get_plugin_info", map[string]any{"id": s.Name})
			if msg != "" || info.ID != s.Name || info.Language != "Go" || !reflect.DeepEqual(info.Example, s.Example) {
				t.Fatal("manifest", msg)
			}
			var want map[string]any
			for _, c := range skillReferences(t, s.Name) {
				if c.ID == "catalog" {
					want = c.Result
				}
			}
			if want == nil {
				t.Fatal("missing reference")
			}
			result, msg := call[skillOutput](t, session, "run_skill", map[string]any{"name": s.Name, "data": s.Example})
			if msg != "" || result.Name != s.Name {
				t.Fatal("run_skill", msg)
			}
			if err := compareSkillValue(s.Name, "", want, result.Result); err != nil {
				t.Fatal(err)
			}
			plugin, msg := call[pluginResult](t, session, "run_plugin", map[string]any{"id": s.Name, "data": s.Example})
			if msg != "" || plugin.ID != s.Name {
				t.Fatal("run_plugin", msg)
			}
			if err := compareSkillValue(s.Name, "", want, plugin.Result); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Compare the source schema in the checkout here so the plugin's own
// tests and release builds need only its module and the Go SDK.
func TestAuditedThesisSchema(t *testing.T) {
	var data struct {
		Input struct {
			Properties struct{ Thesis map[string]any }
		} `json:"input_schema"`
	}
	manifest, err := os.ReadFile("../../plugins/trader-memory-core/manifest.template.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(manifest, &data); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../skills/trader-memory-core/schemas/thesis.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var source map[string]any
	if err = json.Unmarshal(raw, &source); err != nil {
		t.Fatal(err)
	}
	// The relative identifier is not resolvable in the standalone manifest.
	delete(source, "$id")
	if !reflect.DeepEqual(source, data.Input.Properties.Thesis) {
		t.Fatal("embedded schema differs from audited version")
	}
}

func TestMCPBToolCatalog(t *testing.T) {
	raw, err := os.ReadFile("../../packaging/mcpb/manifest.template.json")
	if err != nil {
		t.Fatal(err)
	}
	var bundle struct {
		Tools  []struct{ Name, Description string }
		Server struct {
			Config struct{ Args []string } `json:"mcp_config"`
		}
	}
	if err = json.Unmarshal(raw, &bundle); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(bundle.Server.Config.Args, []string{"serve"}) {
		t.Fatal("unexpected extension arguments")
	}
	expected := map[string]bool{}
	for _, names := range [][]string{readTools, tradingTools, leverageTools} {
		for _, name := range names {
			expected[name] = true
		}
	}
	for _, tool := range bundle.Tools {
		if !expected[tool.Name] || tool.Description == "" {
			t.Fatal("unknown, duplicate or undocumented tool", tool.Name)
		}
		if tool.Name == "run_skill" && !strings.Contains(tool.Description, "approved plugin") {
			t.Fatal("missing plugin approval information")
		}
		delete(expected, tool.Name)
	}
	if len(expected) != 0 {
		t.Fatal("missing tools", expected)
	}
}

// A port adds the project's notice while retaining the complete original MIT terms.
func checkPluginLicense(t *testing.T, group, id, bundled string) {
	t.Helper()
	const project = "Copyright (c) 2026 Amine Tamdy\n"
	const upstream = "Copyright (c) 2026 TraderMonty\n"
	if !strings.Contains(bundled, project+upstream) ||
		strings.Replace(bundled, project, "", 1) != readLicense(t, group) ||
		strings.Replace(bundled, upstream, "", 1) != readLicense(t, ".") {
		t.Fatalf("%s: expected project and upstream MIT notices", id)
	}
}

func readLicense(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../..", dir, "LICENSE"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestProjectLicenses(t *testing.T) {
	project := readLicense(t, ".")
	if !strings.HasPrefix(project, "MIT License\n") {
		t.Fatal("expected MIT license")
	}
	for _, dir := range []string{"sdk/go", "plugins/count-samples", "packaging/claude-code-plugin"} {
		if readLicense(t, dir) != project {
			t.Errorf("%s: license differs from root", dir)
		}
	}
}
