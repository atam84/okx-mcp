package mcpserver

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

//go:embed skills.json
var skillCatalog []byte

type skillSpec struct {
	Name    string         `json:"name"`
	Inputs  string         `json:"inputs"`
	Output  string         `json:"output"`
	Example map[string]any `json:"example"`
}
type skillList struct {
	Configured bool        `json:"configured"`
	Skills     []skillSpec `json:"skills"`
}
type skillInput struct {
	Name string         `json:"name" jsonschema:"exact identifier from list_skills"`
	Data map[string]any `json:"data" jsonschema:"JSON object as documented by list_skills. Never pass credentials, commands or file paths"`
}
type skillOutput struct {
	Name   string         `json:"name"`
	Result map[string]any `json:"result"`
}

func skillPaths(root string) (string, string) {
	python := filepath.Join(root, ".venv", "bin", "python")
	if runtime.GOOS == "windows" {
		python = filepath.Join(root, ".venv", "Scripts", "python.exe")
	}
	return python, filepath.Join(root, "scripts", "mcp_skills.py")
}

// The directory is chosen only by the local operator at startup, never by MCP.
func CheckSkillsDir(root string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("-skills-dir requires an absolute trusted checkout path")
	}
	python, script := skillPaths(root)
	for _, file := range []string{python, script} {
		if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("skills checkout requires the bridge and a local .venv")
		}
	}
	return nil
}

type boundedResult struct{ buf bytes.Buffer }

func (b *boundedResult) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 1<<20 {
		return 0, errors.New("skill output too large")
	}
	return b.buf.Write(p)
}

func runPython(ctx context.Context, root string, in skillInput) (skillOutput, error) {
	var zero skillOutput
	data, err := json.Marshal(in.Data)
	if err != nil || in.Data == nil || len(data) > 256<<10 {
		return zero, fmt.Errorf("expected a JSON data object up to 256 KiB")
	}
	python, script := skillPaths(root)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-B", script, in.Name)
	cmd.Dir = root
	cmd.Env = []string{"LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(data)
	var out boundedResult
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second
	if err = cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return zero, fmt.Errorf("skill failed: check list_skills inputs, local dependencies and output size")
	}
	res := skillOutput{Name: in.Name}
	if json.Unmarshal(out.buf.Bytes(), &res.Result) != nil || res.Result == nil {
		return zero, fmt.Errorf("invalid skill result")
	}
	return res, nil
}

func registerSkills(server *mcp.Server, root string, annotations func(string) *mcp.ToolAnnotations) {
	list := skillList{Configured: root != ""}
	if err := json.Unmarshal(skillCatalog, &list.Skills); err != nil {
		panic(err)
	}
	allowed := map[string]bool{}
	for _, s := range list.Skills {
		allowed[s.Name] = true
	}
	slot := make(chan struct{}, 1)
	mcp.AddTool(server, &mcp.Tool{Name: "list_skills", Description: "List the 13 local analysis and research modules, input examples, output descriptions and Python configuration status.", Annotations: annotations("Local skill catalog")}, func(context.Context, *mcp.CallToolRequest, noInput) (*mcp.CallToolResult, skillList, error) {
		return nil, list, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "run_skill", Description: "Run one configured local offline Python analysis on supplied JSON. Use list_skills first. No access to OKX, personal files, trading or journal updates.", Annotations: annotations("Run local analysis")}, func(ctx context.Context, _ *mcp.CallToolRequest, in skillInput) (*mcp.CallToolResult, skillOutput, error) {
		if !allowed[in.Name] {
			return nil, skillOutput{}, fmt.Errorf("unknown skill, see list_skills")
		}
		if !list.Configured {
			return nil, skillOutput{}, fmt.Errorf("skill execution is off, the local server needs -skills-dir")
		}
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		default:
			return nil, skillOutput{}, fmt.Errorf("skill runner busy")
		}
		r, err := runPython(ctx, root, in)
		return nil, r, err
	})
}
