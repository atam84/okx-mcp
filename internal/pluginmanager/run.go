package pluginmanager

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const (
	MaxInput  = 256 << 10
	maxOutput = 1 << 20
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
	schemas, err := e.contract()
	if err != nil {
		return nil, err
	}
	if example {
		data, err = json.Marshal(e.Manifest.Example)
		if err != nil {
			return nil, err
		}
	}
	var obj map[string]any
	if !uniqueFields(data, false) || json.Unmarshal(data, &obj) != nil || schemas.input.Validate(obj) != nil {
		return nil, errors.New("invalid plugin input, check the input schema")
	}
	request, err := json.Marshal(struct {
		Protocol string          `json:"protocol"`
		ID       string          `json:"id"`
		Data     json.RawMessage `json:"data"`
	}{Protocol, id, data})
	if err != nil || len(request)+1 > MaxInput {
		return nil, errors.New("plugin request exceeds 256 KiB")
	}
	work, err := os.MkdirTemp("", "okx-plugin-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(work)
	path, err := m.stage(e, work)
	if err != nil {
		return nil, err
	}
	timeout := time.Duration(e.Manifest.TimeoutMS) * time.Millisecond
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd, err := pluginCommand(ctx, path)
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
	var reply struct {
		Protocol string          `json:"protocol"`
		ID       string          `json:"id"`
		Result   json.RawMessage `json:"result"`
		Error    json.RawMessage `json:"error"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if !uniqueFields(raw, true) || dec.Decode(&reply) != nil || reply.ID != id || reply.Protocol != Protocol || (reply.Result == nil) == (reply.Error == nil) {
		return nil, errors.New("invalid plugin response envelope")
	}
	if reply.Error != nil {
		var issue struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(reply.Error, &issue) != nil || issue.Code == "" || issue.Message == "" {
			return nil, errors.New("invalid plugin error")
		}
		// Never forward untrusted diagnostics or echoed input.
		return nil, errors.New("plugin reported an application error")
	}
	var result map[string]any
	if json.Unmarshal(reply.Result, &result) != nil || result == nil || c.output.Validate(result) != nil {
		return nil, errors.New("plugin result does not satisfy output schema")
	}
	return reply.Result, nil
}
