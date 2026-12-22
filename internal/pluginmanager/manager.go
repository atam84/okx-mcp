package pluginmanager

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atam84/okx-mcp/sdk/go"
	"github.com/google/jsonschema-go/jsonschema"

	"okx-mcp/internal/localdata"
)

// Manager uses a separate local policy file. No manifest can approve itself.
type Manager struct {
	Dir, Core, Policy string
	// Data collects the market data of plugins that declare data_requests.
	// Without it, those plugins cannot run.
	Data Supplier
}

// Supplier collects the public data a plugin declared, as the JSON of a
// plugin.Market. It runs before the approval lock is taken, so a long
// collection never blocks other runs.
type Supplier interface {
	Supply(ctx context.Context, plugin string, req DataRequests, input map[string]any) ([]byte, error)
}

// SupplyError reports why the market data could not be collected. Unlike a
// plugin failure, its message comes from the core and can be shown.
type SupplyError struct{ Err error }

func (e *SupplyError) Error() string { return "market data: " + e.Err.Error() }
func (e *SupplyError) Unwrap() error { return e.Err }

type approvals struct {
	Version  int               `json:"version"`
	Approved map[string]string `json:"approved"`
}

func (a approvals) check() error {
	if a.Version != 1 || a.Approved == nil {
		return errors.New("invalid plugin approval file")
	}
	for id, pin := range a.Approved {
		if !identifier.MatchString(id) || !digest.MatchString(pin) {
			return errors.New("invalid plugin approval")
		}
	}
	return nil
}

func (m Manager) approvals() (approvals, error) {
	var a approvals
	st, err := os.Lstat(m.Policy)
	if os.IsNotExist(err) {
		return a, nil
	}
	if err != nil {
		return a, err
	}
	if !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return a, errors.New("invalid plugin approval file")
	}
	b, err := os.ReadFile(m.Policy)
	if err != nil || !plugin.ValidObject(b, true) || json.Unmarshal(b, &a) != nil {
		return a, errors.New("cannot read plugin approvals")
	}
	return a, a.check()
}

// The raw manifest includes ID, version, permissions and the executable digest.
// Pin the installation path too, so a second install never inherits approval.
func (m Manager) pin(e Entry) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Join(m.Dir, e.Directory)+"\x00"+string(e.manifestHash[:]))))
}

func (m Manager) Catalog() (Catalog, error) {
	c, err := Scan(m.Dir, m.Core)
	if err != nil {
		return c, err
	}
	a, err := m.approvals()
	if err != nil {
		return Catalog{}, err
	}
	m.applyApprovals(&c, a)
	return c, nil
}
func (m Manager) applyApprovals(c *Catalog, a approvals) {
	for i := range c.Plugins {
		e := &c.Plugins[i]
		if e.Status != "Disabled" || e.Compatibility != "Compatible" {
			continue
		}
		if pin, ok := a.Approved[e.ID]; ok {
			if pin == m.pin(*e) {
				e.Status = "Enabled"
			} else {
				e.Reason = "package changed, approval required"
			}
		}
	}

}

func (c Catalog) Find(id string) (Entry, error) {
	var found Entry
	for _, e := range c.Plugins {
		if e.ID != id || id == "" {
			continue
		}
		if found.ID != "" {
			return Entry{}, errors.New("duplicate plugin id, see plugins list")
		}
		found = e
	}
	if found.ID == "" {
		return Entry{}, errors.New("unknown plugin, see plugins list")
	}
	return found, nil
}

type contract struct{ input, output *jsonschema.Resolved }

// No schema loader, file paths or external references. Protocol 1.0 uses
// inline schemas only, to avoid recursive reference cycles during validation.
func inlineSchema(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, part := range x {
			if k == "$ref" || k == "$dynamicRef" || k == "$recursiveRef" || !inlineSchema(part) {
				return false
			}
		}
	case []any:
		for _, part := range x {
			if !inlineSchema(part) {
				return false
			}
		}
	}
	return true
}

func compileSchema(obj map[string]any) (*jsonschema.Resolved, error) {
	var s jsonschema.Schema
	raw, err := json.Marshal(obj)
	if err != nil || !inlineSchema(obj) || json.Unmarshal(raw, &s) != nil {
		return nil, errors.New("invalid inline schema")
	}
	return s.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
}

func (e Entry) contract() (contract, error) {
	var c contract
	if e.Manifest == nil || e.Status == "Invalid" || e.Compatibility != "Compatible" {
		return c, fmt.Errorf("plugin unavailable: %s", e.Reason)
	}
	var err error
	c.input, err = compileSchema(e.Manifest.InputSchema)
	if err != nil {
		return c, errors.New("invalid input schema, use inline definitions")
	}
	c.output, err = compileSchema(e.Manifest.OutputSchema)
	if err != nil {
		return c, errors.New("invalid output schema, use inline definitions")
	}
	if c.input.Validate(e.Manifest.Example) != nil {
		return c, errors.New("example does not satisfy input schema")
	}
	return c, nil
}

func (e Entry) Validate() error {
	_, err := e.contract()
	return err
}

// SetEnabled never executes a plugin. Revocation also works after removal,
// an incompatible upgrade or an ID collision.
func (m Manager) SetEnabled(id string, enable bool) error {
	if !identifier.MatchString(id) {
		return errors.New("invalid plugin id")
	}
	var pin string
	if enable {
		c, err := m.Catalog()
		if err != nil {
			return err
		}
		e, err := c.Find(id)
		if err != nil {
			return err
		}
		if err = e.Validate(); err != nil {
			return err
		}
		pin = m.pin(e)
	}
	if err := os.MkdirAll(filepath.Dir(m.Policy), 0700); err != nil {
		return err
	}
	_, err := localdata.Update(m.Policy, func(a *approvals, fresh bool) error {
		if fresh {
			*a = approvals{1, map[string]string{}}
		}
		if err := a.check(); err != nil {
			return err
		}
		if enable {
			a.Approved[id] = pin
		} else {
			if _, ok := a.Approved[id]; !ok {
				return errors.New("plugin has no local approval")
			}
			delete(a.Approved, id)
		}
		return nil
	})
	return err
}
