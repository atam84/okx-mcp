package plugin

import (
	"encoding/json"
	"errors"
	"io"
	"os"
)

// WatchDetector is the capability of a plugin that the watch service runs
// as a detector (PL-05), named plugin:ID in a watch entry. Such a plugin
// declares no data_requests: the core gives it the candles the pass read.
const WatchDetector = "watch-detector"

// WatchIndicators is a second capability of a detector plugin: the core then
// fills Watch.Indicators.
const WatchIndicators = "watch-indicators"

// Severities of a detector event: an action event wakes the agent, an info
// event does not.
const (
	Info   = "info"
	Action = "action"
)

// DetectorInput is the input of a detector plugin. Its input schema
// describes watch.params, which the core checks when the entry is added.
type DetectorInput struct {
	Watch Watch `json:"watch"`
}

// Watch is one pass of one watch entry on one instrument.
type Watch struct {
	Entry      string `json:"entry"`
	Instrument string `json:"instrument"`
	// Params are the entry's parameters for this plugin, {} when none.
	Params json.RawMessage `json:"params"`
	// State is what the plugin returned at its last pass for this entry and
	// instrument: null at first, or after 8 days without a pass.
	State json.RawMessage `json:"state"`
	// LastPrice is the last traded price at the pass.
	LastPrice float64 `json:"last_price"`
	// SinceMS is the previous successful pass of the instrument: a touch
	// detector reads the 5-minute candles that end after it.
	SinceMS int64    `json:"since_ms"`
	NowMS   int64    `json:"now_ms"`
	Held    bool     `json:"held"`
	Tags    []string `json:"tags,omitempty"`
	// M5 holds the last 199 closed candles, H1 the last 250, oldest first,
	// then the period in progress, whose close is LastPrice. A missing slot
	// repeats the previous close without volume. A pair without that much
	// history gets the last 99 of each.
	M5 []Bar `json:"m5"`
	H1 []Bar `json:"h1"`
	// Indicators holds the indicators of the 5m and 1h candles, by
	// timeframe, for a plugin that declares WatchIndicators. A timeframe
	// without 250 consecutive closed candles is absent.
	Indicators map[string]WatchIndicatorSet `json:"indicators,omitempty"`
}

// WatchIndicatorSet holds the indicators of one timeframe at a pass.
type WatchIndicatorSet struct {
	// Closed is the last closed candle: final values.
	Closed Indicators `json:"closed"`
	// Current values the candle in progress at LastPrice; they change until
	// it closes.
	Current Indicators `json:"current"`
}

// DetectorOutput is the result of a detector plugin. The core records each
// event unless the same key fired within its cooldown, and keeps State for
// the next pass: an absent or null State keeps the previous one.
type DetectorOutput struct {
	Events []DetectorEvent  `json:"events"`
	State  *json.RawMessage `json:"state,omitempty"`
}

// DetectorEvent is one event. Limits: at most 10 events a pass; Kind 1 to
// 40 of a-z, 0-9 and '-'; Key 1 to 80 of letters, digits, '.', '_', ':'
// and '-'; Message 1 to 300 characters without control characters; Data
// an object up to 4 KiB; State an object up to 16 KiB.
type DetectorEvent struct {
	Kind string `json:"kind"`
	// Severity is info (the default) or action. An @info or @action suffix
	// on the entry's detector overrides it.
	Severity string `json:"severity,omitempty"`
	Message  string `json:"message"`
	// Key identifies the event for deduplication within the entry.
	Key string `json:"key"`
	// CooldownMinutes is how long the same key stays quiet: 0 means the
	// default of 240, at most 10080.
	CooldownMinutes int             `json:"cooldown_minutes,omitempty"`
	Data            json.RawMessage `json:"data,omitempty"`
}

// HandleDetector is Handle for a detector plugin: detect receives the pass
// and its parameters decoded into P, which rejects unknown fields. Fields a
// newer core adds to the pass are ignored.
func HandleDetector[P any](r io.Reader, w io.Writer, id string, detect func(Watch, P) (DetectorOutput, error)) error {
	return Handle(r, w, id, func(data json.RawMessage) (DetectorOutput, error) {
		var in DetectorInput
		if json.Unmarshal(data, &in) != nil {
			return DetectorOutput{}, errors.New("invalid pass")
		}
		var params P
		raw := in.Watch.Params
		if len(raw) == 0 || string(raw) == "null" {
			raw = json.RawMessage("{}")
		}
		if decode(raw, &params) != nil {
			return DetectorOutput{}, errors.New("invalid params")
		}
		out, err := detect(in.Watch, params)
		if out.Events == nil {
			out.Events = []DetectorEvent{}
		}
		return out, err
	})
}

// MainDetector is Main for a detector plugin.
func MainDetector[P any](id string, detect func(Watch, P) (DetectorOutput, error)) {
	if HandleDetector(os.Stdin, os.Stdout, id, detect) != nil {
		os.Exit(1)
	}
}
