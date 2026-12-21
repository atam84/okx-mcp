package pluginmanager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

const (
	MaxInput  = plugin.MaxInput
	maxOutput = plugin.MaxOutput
)

// Test exercises the published example through the same contract as Run.
func (m Manager) Test(ctx context.Context, id string) (json.RawMessage, error) {
	return m.invoke(ctx, id, nil, true, nil)
}

func (m Manager) Run(ctx context.Context, id string, data []byte) (json.RawMessage, error) {
	return m.invoke(ctx, id, data, false, nil)
}

// RunListed prevents execution against a stale MCP contract after an upgrade.
func (m Manager) RunListed(ctx context.Context, listed Entry, data []byte) (json.RawMessage, error) {
	return m.invoke(ctx, listed.ID, data, false, &listed)
}

func (m Manager) invoke(ctx context.Context, id string, data []byte, example bool, listed *Entry) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) > MaxInput {
		return nil, errors.New("plugin input exceeds 256 KiB")
	}
	// Collect declared market data first, without the lock. The pin then
	// proves the manifest that asked for it is the one that runs.
	var market []byte
	pinned := ""
	if c, err := m.Catalog(); err == nil {
		if e, err := c.Find(id); err == nil && e.Status == "Enabled" && e.Manifest.DataRequests != nil {
			input, obj, err := e.input(data, example)
			if err != nil {
				return nil, err
			}
			if m.Data == nil {
				return nil, &SupplyError{errors.New("this plugin needs market data, which this command cannot supply")}
			}
			if market, err = m.Data.Supply(ctx, id, *e.Manifest.DataRequests, obj); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				return nil, &SupplyError{err}
			}
			if len(market) > plugin.MaxMarket {
				return nil, &SupplyError{errors.New("market data exceeds 64 MiB, ask for fewer instruments or days")}
			}
			data, example, pinned = input, false, m.pin(e)
		}
	}
	// The same interprocess lock protects localdata.Update. Hold it through
	// execution so a successful revocation cannot race a pending launch.
	lock := m.Policy + ".lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		if os.IsNotExist(err) {
			return nil, errors.New("plugin has no local approval")
		}
		return nil, errors.New("plugin runner busy or approval lock unavailable")
	}
	defer os.Remove(lock)
	c, err := m.Catalog()
	if err != nil {
		return nil, err
	}
	e, err := c.Find(id)
	if err != nil {
		return nil, err
	}
	if listed != nil && (listed.Status != "Enabled" || m.pin(e) != m.pin(*listed)) {
		return nil, errors.New("plugin changed or disabled, refresh the catalog")
	}
	if e.Status != "Enabled" {
		return nil, errors.New("plugin disabled or changed, check plugins validate and local approval")
	}
	if (e.Manifest.DataRequests != nil) != (pinned != "") || pinned != "" && m.pin(e) != pinned {
		return nil, errors.New("plugin changed during data collection, run it again")
	}
	schemas, err := e.contract()
	if err != nil {
		return nil, err
	}
	data, _, err = e.input(data, example)
	if err != nil {
		return nil, err
	}
	req := plugin.Request{Protocol: Protocol, ID: id, Data: data}
	if market != nil {
		req.Market = plugin.MarketFile
	}
	request, err := json.Marshal(req)
	if err != nil || len(request)+1 > MaxInput {
		return nil, errors.New("plugin request exceeds 256 KiB")
	}
	work, err := os.MkdirTemp("", "okx-plugin-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	if market != nil {
		// Read-only for the plugin, removed with the directory.
		if err := os.WriteFile(filepath.Join(work, plugin.MarketFile), market, 0400); err != nil {
			return nil, err
		}
	}
	path, err := m.stage(e, work)
	if err != nil {
		return nil, err
	}
	// The timeout counts the plugin's own work, never the data collection.
	timeout := time.Duration(e.Manifest.TimeoutMS) * time.Millisecond
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := pluginCommand(ctx, path, int((timeout+time.Second-1)/time.Second))
	if err != nil {
		return nil, err
	}
	cmd.Dir = work
	cmd.Env = []string{"LANG=C.UTF-8", "GOMEMLIMIT=512MiB", "PATH=/usr/bin:/bin"}
	cmd.Stdin = bytes.NewReader(append(request, '\n'))
	var output boundedOutput
	cmd.Stdout = &output
	cmd.WaitDelay = 250 * time.Millisecond
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.overflow {
		return nil, errors.New("plugin output exceeds 1 MiB")
	}
	if err != nil {
		return nil, errors.New("plugin execution failed")
	}
	return schemas.response(id, output.buf.Bytes())
}

// input returns the request data, the example when asked, checked against
// the input schema, and its decoded object.
func (e Entry) input(data []byte, example bool) ([]byte, map[string]any, error) {
	schemas, err := e.contract()
	if err != nil {
		return nil, nil, err
	}
	if example {
		if data, err = json.Marshal(e.Manifest.Example); err != nil {
			return nil, nil, err
		}
	}
	var obj map[string]any
	if !plugin.ValidObject(data, false) || json.Unmarshal(data, &obj) != nil {
		return nil, nil, errors.New("invalid plugin input, check the input schema")
	}
	if err := schemas.input.Validate(obj); err != nil {
		return nil, nil, schemaError(err)
	}
	return data, obj, nil
}

// Run a private copy of the exact bytes we hash. Reopening the installed
// executable for execution after checking its digest would permit replacement.
func (m Manager) stage(e Entry, dir string) (string, error) {
	pkg, err := os.OpenRoot(filepath.Join(m.Dir, e.Directory))
	if err != nil {
		return "", err
	}
	defer pkg.Close()
	src, err := openRegular(pkg, e.Manifest.Executable, maxExecutable, runtime.GOOS != "windows")
	if err != nil {
		return "", err
	}
	defer src.Close()
	name := "plugin"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	path := filepath.Join(dir, name)
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), io.LimitReader(src, maxExecutable+1))
	closeErr := dst.Close()
	if err != nil || closeErr != nil || n > maxExecutable || hex.EncodeToString(h.Sum(nil)) != e.Manifest.SHA256 {
		return "", errors.New("cannot stage verified plugin executable")
	}
	return path, nil
}

type boundedOutput struct {
	buf      bytes.Buffer
	overflow bool
}

func (w *boundedOutput) Write(p []byte) (int, error) {
	if w.buf.Len()+len(p) > maxOutput {
		w.overflow = true
		return 0, errors.New("output limit")
	}
	return w.buf.Write(p)
}

func (c contract) response(id string, raw []byte) (json.RawMessage, error) {
	var reply plugin.Response
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if !plugin.ValidObject(raw, true) || dec.Decode(&reply) != nil || reply.ID != id || reply.Protocol != Protocol || (reply.Result == nil) == (reply.Error == nil) {
		return nil, errors.New("invalid plugin response envelope")
	}
	if reply.Error != nil {
		var issue struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Field   string `json:"field"`
			Rule    string `json:"rule"`
		}
		if json.Unmarshal(reply.Error, &issue) != nil || issue.Code == "" || issue.Message == "" {
			return nil, errors.New("invalid plugin error")
		}
		// Never forward untrusted diagnostics or echoed input. A field path and
		// rule token are checked against the SDK patterns, which exclude values.
		if field := (plugin.FieldError{Field: issue.Field, Rule: issue.Rule}); issue.Code == "invalid_field" && field.Valid() {
			return nil, fmt.Errorf("plugin rejected input field %s: %s", field.Field, field.Rule)
		}
		return nil, errors.New("plugin reported an application error")
	}
	var result map[string]any
	if json.Unmarshal(reply.Result, &result) != nil || result == nil || c.output.Validate(result) != nil {
		return nil, errors.New("plugin result does not satisfy output schema")
	}
	return reply.Result, nil
}

var (
	schemaStep  = regexp.MustCompile(`validating (/[A-Za-z0-9_$/-]*): `)
	schemaWord  = regexp.MustCompile(`^[A-Za-z]+`)
	schemaNames = regexp.MustCompile(`"([A-Za-z0-9_-]{1,64})"`)
)

// schemaError names the deepest failing schema location and keyword, such as
// "theses[].status_history[].at (type)". The validator's own message quotes
// input values, so only schema names and property keys survive.
func schemaError(err error) error {
	const generic = "invalid plugin input, check the input schema"
	msg := err.Error()
	path, rest := "", msg
	if steps := schemaStep.FindAllStringSubmatchIndex(msg, -1); len(steps) > 0 {
		last := steps[len(steps)-1]
		path, rest = fieldPath(msg[last[2]:last[3]]), msg[last[1]:]
	} else if _, after, ok := strings.Cut(msg, "validating root: "); ok {
		rest = after
	}
	keyword := schemaWord.FindString(rest)
	switch keyword {
	case "type", "enum", "const", "pattern", "format", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf",
		"minLength", "maxLength", "minItems", "maxItems", "uniqueItems", "minProperties", "maxProperties", "anyOf", "oneOf", "allOf", "not":
	case "required", "unexpected":
		if keyword == "unexpected" {
			keyword = "additional_properties"
		}
		var names []string
		for _, m := range schemaNames.FindAllStringSubmatch(rest, 5) {
			names = append(names, join(path, m[1]))
		}
		if len(names) == 0 {
			return errors.New(generic)
		}
		return fmt.Errorf("invalid plugin input at %s (%s), check the input schema", strings.Join(names, ", "), keyword)
	default:
		return errors.New(generic)
	}
	if path == "" {
		return fmt.Errorf("invalid plugin input (%s), check the input schema", keyword)
	}
	return fmt.Errorf("invalid plugin input at %s (%s), check the input schema", path, keyword)
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// fieldPath turns /properties/theses/items/properties/at into theses[].at.
func fieldPath(pointer string) string {
	parts := strings.Split(strings.Trim(pointer, "/"), "/")
	path := ""
	for i := 0; i < len(parts); i++ {
		switch parts[i] {
		case "properties", "patternProperties", "$defs", "definitions":
			if i+1 < len(parts) && parts[i] == "properties" {
				path = join(path, parts[i+1])
			}
			i++
		case "items", "additionalItems":
			path += "[]"
		case "additionalProperties":
			path = join(path, "*")
		case "prefixItems", "allOf", "anyOf", "oneOf":
			i++
		}
	}
	return path
}
