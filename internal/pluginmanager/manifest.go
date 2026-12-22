// Package pluginmanager inspects local plugin packages without executing them.
package pluginmanager

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/atam84/okx-mcp/sdk/go"
	"golang.org/x/mod/semver"
)

const Protocol = plugin.Protocol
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
	// DataRequests asks the core for public market data, written to the
	// plugin's private working directory before it starts.
	DataRequests *DataRequests `json:"data_requests,omitempty"`
}

// DataRequests declares the public data a plugin needs. The caller chooses
// the instruments, window and decision time with the reserved input fields
// instruments, top, days, as_of and offline, within these bounds.
type DataRequests struct {
	Universe Universe       `json:"universe"`
	Candles  *CandleRequest `json:"candles,omitempty"`
	Tickers  bool           `json:"tickers,omitempty"`
	News     *Window        `json:"news,omitempty"`
	Unlocks  *Window        `json:"unlocks,omitempty"`
}

// Universe bounds the instruments. Without explicit instruments the core
// takes the DefaultTop live Spot USDT pairs by 24-hour volume, skipping the
// listed base assets.
type Universe struct {
	DefaultTop int      `json:"default_top"`
	Max        int      `json:"max"`
	SkipAssets []string `json:"skip_assets,omitempty"`
}

type CandleRequest struct {
	Timeframes  []string `json:"timeframes"`
	DefaultDays int      `json:"default_days"`
	MaxDays     int      `json:"max_days"`
}

// Window covers news published in the Days before as_of, or unlocks in the
// Days after it.
type Window struct {
	Days int `json:"days"`
}

// MaxTimeout applies to plugins that receive market data; others keep 10 s.
const (
	MaxTimeout     = 60000
	maxPlainTime   = 10000
	maxSupplyBars  = 600000
	maxSkipAssets  = 200
	maxUniverse    = 100
	maxCandleDays  = 365
	maxNewsDays    = 90
	maxUnlocksDays = 180
)

var (
	barsPerDay = map[string]int{"5m": 288, "1h": 24, "4h": 6, "1d": 1, "1d_okx": 1}
	assetName  = regexp.MustCompile(`^[A-Z0-9]{1,30}$`)
)

func (d *DataRequests) valid() bool {
	u := d.Universe
	if u.Max < 1 || u.Max > maxUniverse || u.DefaultTop < 1 || u.DefaultTop > u.Max || len(u.SkipAssets) > maxSkipAssets {
		return false
	}
	for _, a := range u.SkipAssets {
		if !assetName.MatchString(a) {
			return false
		}
	}
	if c := d.Candles; c != nil {
		if len(c.Timeframes) == 0 || c.MaxDays < 1 || c.MaxDays > maxCandleDays || c.DefaultDays < 1 || c.DefaultDays > c.MaxDays {
			return false
		}
		total, seen := 0, map[string]bool{}
		for _, tf := range c.Timeframes {
			n, ok := barsPerDay[tf]
			if !ok || seen[tf] {
				return false
			}
			seen[tf] = true
			total += n * c.MaxDays * u.Max
		}
		if total > maxSupplyBars {
			return false
		}
	}
	if d.Candles == nil && !d.Tickers && d.News == nil && d.Unlocks == nil {
		return false
	}
	return (d.News == nil || d.News.Days >= 1 && d.News.Days <= maxNewsDays) && (d.Unlocks == nil || d.Unlocks.Days >= 1 && d.Unlocks.Days <= maxUnlocksDays)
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

func parseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	if len(raw) > maxManifest || !plugin.ValidObject(raw, true) {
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
	case m.Permissions == nil || len(m.Permissions) != 0 || m.TimeoutMS < 0 || m.TimeoutMS > maxPlainTime && (m.DataRequests == nil || m.TimeoutMS > MaxTimeout):
		return Manifest{}, errors.New("invalid permissions or timeout")
	case m.DataRequests != nil && !m.DataRequests.valid():
		return Manifest{}, errors.New("invalid data_requests")
	case !validCapabilities(m.Capabilities, m.DataRequests != nil):
		return Manifest{}, errors.New("invalid capabilities: up to 8 distinct names, a watch-detector declares no data_requests, and watch-indicators needs watch-detector")
	case m.InputSchema["type"] != "object" || m.OutputSchema["type"] != "object" || m.Example == nil:
		return Manifest{}, errors.New("expected object schemas and example")
	}
	return m, nil
}

// validCapabilities checks the declared capabilities. A watch detector
// receives its candles from the watch pass, never from data_requests.
func validCapabilities(list []string, data bool) bool {
	if len(list) > 8 {
		return false
	}
	if slices.Contains(list, plugin.WatchIndicators) && !slices.Contains(list, WatchDetector) {
		return false
	}
	seen := map[string]bool{}
	for _, c := range list {
		if !identifier.MatchString(c) || seen[c] || c == WatchDetector && data {
			return false
		}
		seen[c] = true
	}
	return true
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
