// Package pluginmanager inspects local plugin packages without executing them.
package pluginmanager

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/semver"
)

const Protocol = "1.0"
const maxManifest = 64 << 10

type Manifest struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Version      string         `json:"version"`
	Language     string         `json:"language"`
	Description  string         `json:"description"`
	Protocol     string         `json:"protocol"`
	CoreMin      string         `json:"core_min"`
	CoreMax      string         `json:"core_max_exclusive"`
	Platform     string         `json:"platform"`
	Executable   string         `json:"executable"`
	SHA256       string         `json:"sha256"`
	Permissions  []string       `json:"permissions"`
	InputSchema  map[string]any `json:"input_schema"`
	OutputSchema map[string]any `json:"output_schema"`
	Example      map[string]any `json:"example"`
	Author       string         `json:"author,omitempty"`
	Category     string         `json:"category,omitempty"`
	Capabilities []string       `json:"capabilities,omitempty"`
	TimeoutMS    int            `json:"timeout_ms,omitempty"`
}

var (
	identifier = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)
	language   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+#._-]{0,31}$`)
	protocol   = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)
	platform   = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9]+$`)
	fileName   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,126}$`)
	digest     = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func validVersion(v string) bool {
	// x/mod accepts abbreviated v1 and v1.2 too. Require all three components.
	base, _, _ := strings.Cut(v, "+")
	base, _, _ = strings.Cut(base, "-")
	return len(v) <= 80 && strings.Count(base, ".") == 2 && semver.IsValid("v"+v)
}

// Reject duplicate keys at every level before decoding into maps. For
// protocol objects also disallow case aliases of top-level struct fields.
func uniqueFields(raw []byte, protocolObject bool) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var visit func(int) bool
	visit = func(depth int) bool {
		if depth > 64 {
			return false
		}
		tok, err := dec.Token()
		if err != nil || depth == 0 && tok != json.Delim('{') {
			return false
		}
		switch tok {
		case json.Delim('{'):
			seen := make(map[string]bool)
			for dec.More() {
				k, err := dec.Token()
				key, ok := k.(string)
				if err != nil || !ok || seen[key] || protocolObject && depth == 0 && strings.ToLower(key) != key {
					return false
				}
				seen[key] = true
				if !visit(depth + 1) {
					return false
				}
			}
		case json.Delim('['):
			for dec.More() {
				if !visit(depth + 1) {
					return false
				}
			}
		default:
			return true
		}
		_, err = dec.Token()
		return err == nil
	}
	return visit(0)
}

func parseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	if len(raw) > maxManifest || !uniqueFields(raw, true) {
		return m, errors.New("invalid manifest or duplicate fields")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&m) != nil || d.Decode(new(any)) != io.EOF {
		return Manifest{}, errors.New("invalid manifest fields")
	}
	switch {
	case !identifier.MatchString(m.ID) || strings.TrimSpace(m.Name) == "" || strings.TrimSpace(m.Description) == "":
		return Manifest{}, errors.New("invalid id, name or description")
	case !language.MatchString(m.Language):
		return Manifest{}, errors.New("invalid language")
	case !validVersion(m.Version) || !validVersion(m.CoreMin) || !validVersion(m.CoreMax) ||
		semver.Compare("v"+m.CoreMin, "v"+m.CoreMax) >= 0:
		return Manifest{}, errors.New("invalid version or core range")
	case !protocol.MatchString(m.Protocol) || !platform.MatchString(m.Platform):
		return Manifest{}, errors.New("invalid protocol or platform")
	case !fileName.MatchString(m.Executable) || !filepath.IsLocal(m.Executable) || strings.HasSuffix(m.Executable, ".") || !digest.MatchString(m.SHA256):
		return Manifest{}, errors.New("invalid executable or sha256")
	case m.Permissions == nil || len(m.Permissions) != 0 || m.TimeoutMS < 0 || m.TimeoutMS > 10000:
		return Manifest{}, errors.New("invalid permissions or timeout")
	case m.InputSchema["type"] != "object" || m.OutputSchema["type"] != "object" || m.Example == nil:
		return Manifest{}, errors.New("expected object schemas and example")
	}
	return m, nil
}

func (m Manifest) incompatibility(core, target string) string {
	switch {
	case !validVersion(core):
		return "unknown core version"
	case semver.Compare("v"+core, "v"+m.CoreMin) < 0 || semver.Compare("v"+core, "v"+m.CoreMax) >= 0:
		return "core version outside supported range"
	case m.Protocol != Protocol:
		return "unsupported protocol"
	case m.Platform != target:
		return "unsupported platform"
	}
	return ""
}
