// Package watch evaluates the watch list (PL-03) with built-in detectors
// (PL-04) and records their events. It reads public market data, the local
// order journal and the local news database. It never sends an order and
// needs no key.
package watch

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
)

// Severities: an action event wakes the agent, an info event does not.
const (
	Info   = "info"
	Action = "action"
)

// AllOrders is the instrument of an entry that watches every instrument
// with an open order in the journal. It takes order-touch only.
const AllOrders = "*"

// Limits of the watch list.
const (
	MaxEntries   = 200
	maxDetectors = 10
	maxNote      = 200
	maxTags      = 5
	MaxTTL       = 365 * 24 * time.Hour
)

// Detector is one parsed detector specification,
// NAME[:ARG...][@info|@action].
type Detector struct {
	Name     string
	Severity string // empty: the detector's default
	Level    float64
	Up       bool // price-cross up, daily-close-level above
	Frame    string
	Period   int
	A, B     float64 // big-move 1h/4h, volume-spike ratio/move, range-swing step/min
	C, D     float64 // rsi high and rise (A low, B drop)
}

// Names lists the built-in detectors.
var Names = []string{"price-cross", "big-move", "rsi", "volume-spike", "daily-close-level", "regime", "news-risk", "order-touch", "range-swing"}

var (
	entryID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	specRe  = regexp.MustCompile(`^[a-z-]{1,20}(:[A-Za-z0-9._-]{1,20}){0,4}(@(info|action))?$`)
)

func number(s string, lo, hi float64) (float64, bool) {
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && !math.IsInf(v, 0) && v >= lo && v <= hi
}

// ParseDetector reads one specification.
func ParseDetector(spec string) (Detector, error) {
	if !specRe.MatchString(spec) {
		return Detector{}, fmt.Errorf("invalid detector %q: use NAME[:ARG...][@info|@action]", spec)
	}
	var d Detector
	if i := strings.IndexByte(spec, '@'); i >= 0 {
		spec, d.Severity = spec[:i], spec[i+1:]
	}
	parts := strings.Split(spec, ":")
	d.Name = parts[0]
	args := parts[1:]
	bad := func(usage string) (Detector, error) {
		return Detector{}, fmt.Errorf("invalid %s: use %s", d.Name, usage)
	}
	nums := func(ranges ...[2]float64) ([]float64, bool) {
		out := make([]float64, len(args))
		for i, a := range args {
			v, ok := number(a, ranges[i][0], ranges[i][1])
			if !ok {
				return nil, false
			}
			out[i] = v
		}
		return out, true
	}
	frame := func(s string) bool { return s == "1d" || s == "1d_okx" }
	switch d.Name {
	case "price-cross":
		if len(args) != 2 || args[1] != "up" && args[1] != "down" {
			return bad("price-cross:PRICE:up|down")
		}
		v, ok := number(args[0], 1e-12, 1e12)
		if !ok || v <= 0 {
			return bad("price-cross:PRICE:up|down")
		}
		d.Level, d.Up = v, args[1] == "up"
	case "big-move":
		if len(args) != 0 {
			v, ok := nums([2]float64{0.1, 100}, [2]float64{0.1, 100})
			if len(args) != 2 || !ok {
				return bad("big-move or big-move:PCT_1H:PCT_4H")
			}
			d.A, d.B = v[0], v[1]
		}
	case "rsi":
		d.A, d.B, d.C, d.D = 25, -8, 78, 10
		if len(args) != 0 {
			v, ok := nums([2]float64{0, 100}, [2]float64{-100, 0}, [2]float64{0, 100}, [2]float64{0, 10000})
			if len(args) != 4 || !ok || v[0] >= v[2] {
				return bad("rsi or rsi:LOW:DROP_24H:HIGH:RISE_24H, such as rsi:25:-8:78:10")
			}
			d.A, d.B, d.C, d.D = v[0], v[1], v[2], v[3]
		}
	case "volume-spike":
		d.A, d.B = 4, 2
		if len(args) != 0 {
			v, ok := nums([2]float64{1, 1000}, [2]float64{0, 100})
			if len(args) != 2 || !ok {
				return bad("volume-spike or volume-spike:RATIO:PCT_1H")
			}
			d.A, d.B = v[0], v[1]
		}
	case "daily-close-level":
		if len(args) != 3 || args[1] != "below" && args[1] != "above" || !frame(args[2]) {
			return bad("daily-close-level:PRICE:below|above:1d|1d_okx")
		}
		v, ok := number(args[0], 1e-12, 1e12)
		if !ok {
			return bad("daily-close-level:PRICE:below|above:1d|1d_okx")
		}
		d.Level, d.Up, d.Frame = v, args[1] == "above", args[2]
	case "regime":
		if len(args) != 2 || !frame(args[1]) {
			return bad("regime:SMA_DAYS:1d|1d_okx, such as regime:50:1d_okx")
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 2 || n > 200 {
			return bad("regime:SMA_DAYS:1d|1d_okx with 2 to 200 days")
		}
		d.Period, d.Frame = n, args[1]
	case "range-swing":
		d.Period = 48
		if len(args) == 3 {
			n, err := strconv.Atoi(args[2])
			if err != nil || n < 6 || n > 96 {
				return bad("range-swing:STEP_PCT:MIN_PER_DAY[:HOURS] with 6 to 96 hours")
			}
			d.Period, args = n, args[:2]
		}
		v, ok := nums([2]float64{0.1, 50}, [2]float64{0.1, 100})
		if len(args) != 2 || !ok {
			return bad("range-swing:STEP_PCT:MIN_PER_DAY[:HOURS]")
		}
		d.A, d.B = v[0], v[1]
	case "news-risk", "order-touch":
		if len(args) != 0 {
			return bad(d.Name)
		}
	default:
		return Detector{}, fmt.Errorf("unknown detector %q, use one of %s", d.Name, strings.Join(Names, ", "))
	}
	return d, nil
}

// String is the canonical specification.
func (d Detector) String() string {
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	var args []string
	switch d.Name {
	case "price-cross":
		args = []string{f(d.Level), map[bool]string{true: "up", false: "down"}[d.Up]}
	case "big-move":
		if d.A > 0 {
			args = []string{f(d.A), f(d.B)}
		}
	case "rsi":
		args = []string{f(d.A), f(d.B), f(d.C), f(d.D)}
	case "volume-spike":
		args = []string{f(d.A), f(d.B)}
	case "daily-close-level":
		args = []string{f(d.Level), map[bool]string{true: "above", false: "below"}[d.Up], d.Frame}
	case "regime":
		args = []string{strconv.Itoa(d.Period), d.Frame}
	case "range-swing":
		args = []string{f(d.A), f(d.B), strconv.Itoa(d.Period)}
	}
	s := strings.Join(append([]string{d.Name}, args...), ":")
	if d.Severity != "" {
		s += "@" + d.Severity
	}
	return s
}

// Entry is a parsed watch-list entry.
type Entry struct {
	datastore.WatchEntry
	Specs []Detector `json:"-"`
}

// MarshalJSON shows the detectors as their specifications.
func (e Entry) MarshalJSON() ([]byte, error) {
	type plain datastore.WatchEntry
	specs := make([]string, len(e.Specs))
	for i, d := range e.Specs {
		specs[i] = d.String()
	}
	return json.Marshal(struct {
		plain
		Detectors []string `json:"detectors"`
	}{plain(e.WatchEntry), specs})
}

// NewEntry validates an entry to add. ttl 0 never expires.
func NewEntry(id, instrument string, specs []string, source, note string, held bool, ttl time.Duration, now time.Time) (Entry, error) {
	instrument = strings.ToUpper(strings.TrimSpace(instrument))
	if id == "" {
		id = instrument
		if instrument == AllOrders {
			id = "orders"
		}
	}
	if !entryID.MatchString(id) {
		return Entry{}, errors.New("entry ID: 1 to 64 letters, digits, '.', '_', ':' or '-'")
	}
	if instrument != AllOrders && !bars.SpotUSDT.MatchString(instrument) {
		return Entry{}, errors.New("instrument must be a Spot USDT pair such as SOL-USDT, or * for every instrument with an open order")
	}
	if source != "user" && source != "agent" && source != "scanner" {
		return Entry{}, errors.New("source must be user, agent or scanner")
	}
	if len([]rune(note)) > maxNote || strings.ContainsFunc(note, func(r rune) bool { return r < 0x20 }) {
		return Entry{}, fmt.Errorf("note: at most %d characters, no control characters", maxNote)
	}
	if ttl < 0 || ttl > MaxTTL {
		return Entry{}, errors.New("TTL must be 0 (never expires) to 365 days")
	}
	if len(specs) == 0 || len(specs) > maxDetectors {
		return Entry{}, fmt.Errorf("give 1 to %d detectors", maxDetectors)
	}
	e := Entry{WatchEntry: datastore.WatchEntry{ID: id, Instrument: instrument, Source: source, Note: note, Held: held, AddedMS: now.UnixMilli(), UpdatedMS: now.UnixMilli()}}
	if ttl > 0 {
		e.ExpiresMS = now.Add(ttl).UnixMilli()
	}
	seen := map[string]bool{}
	for _, s := range specs {
		d, err := ParseDetector(strings.TrimSpace(s))
		if err != nil {
			return Entry{}, err
		}
		if seen[d.String()] {
			return Entry{}, fmt.Errorf("duplicate detector %s", d)
		}
		seen[d.String()] = true
		if instrument == AllOrders && d.Name != "order-touch" {
			return Entry{}, errors.New("the * entry takes order-touch only")
		}
		e.Specs = append(e.Specs, d)
	}
	texts := make([]string, len(e.Specs))
	for i, d := range e.Specs {
		texts[i] = d.String()
	}
	raw, _ := json.Marshal(texts)
	e.Detectors = string(raw)
	return e, nil
}

// ParseTTL reads a lifetime: Nd, Nh or a Go duration; 0 or empty never
// expires.
func ParseTTL(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "0" {
		return 0, nil
	}
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 {
			return 0, errors.New("-ttl: use 7d, 12h or 0")
		}
		return time.Duration(n) * 24 * time.Hour, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, errors.New("-ttl: use 7d, 12h or 0")
	}
	return d, nil
}

// SetTags links the entry to order tags or strategies, such as T-ARB-4 or
// F-SOL-12: at most 5, each a valid journal tag.
func (e *Entry) SetTags(tags []string) error {
	var out []string
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		tag, _, err := journal.ParseTag(t)
		if err != nil {
			return fmt.Errorf("tag %q: %w", t, err)
		}
		if !slices.Contains(out, tag) {
			out = append(out, tag)
		}
	}
	if len(out) > maxTags {
		return fmt.Errorf("at most %d tags", maxTags)
	}
	e.Tags = out
	return nil
}

// Parse reads a stored entry.
func Parse(w datastore.WatchEntry) (Entry, error) {
	var texts []string
	if err := json.Unmarshal([]byte(w.Detectors), &texts); err != nil {
		return Entry{WatchEntry: w}, errors.New("invalid stored detectors")
	}
	e := Entry{WatchEntry: w}
	for _, t := range texts {
		d, err := ParseDetector(t)
		if err != nil {
			return e, err
		}
		e.Specs = append(e.Specs, d)
	}
	return e, nil
}

// Expired reports whether the entry's TTL has passed.
func (e Entry) Expired(now time.Time) bool { return e.ExpiresMS > 0 && e.ExpiresMS <= now.UnixMilli() }

// dailyNeed is the closed daily candles a detector reads, by frame.
func (d Detector) dailyNeed() (string, int) {
	switch d.Name {
	case "daily-close-level":
		return d.Frame, 3
	case "regime":
		return d.Frame, d.Period + 5
	}
	return "", 0
}
