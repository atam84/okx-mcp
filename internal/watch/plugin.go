package watch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atam84/okx-mcp/sdk/go"
	"okx-mcp/internal/indicators"
)

// PluginSource is a Source that can run detector plugins (PL-05). A pass
// whose source cannot reports their detectors as failing.
type PluginSource interface {
	// Detect runs the approved detector plugin id on input and returns
	// its result, checked against the plugin's output schema.
	Detect(ctx context.Context, id string, input []byte) (json.RawMessage, error)
}

// Limits of a detector plugin's result.
const (
	maxPluginEvents = 10
	maxPluginState  = 16 << 10
	maxPluginData   = 4 << 10
	maxPluginText   = 300
	maxCooldown     = 7 * 24 * time.Hour
	// maxPluginRuns bounds the plugin runs of one pass.
	maxPluginRuns = 50
)

var (
	pluginKind = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	pluginKey  = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,80}$`)
)

func pluginBars(list []Bar) []plugin.Bar {
	out := make([]plugin.Bar, len(list))
	for i, b := range list {
		out[i] = plugin.Bar{OpenMS: b.OpenMS, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close, VolumeUSDT: b.VolumeQuote}
	}
	return out
}

// runPlugin runs a plugin detector on one instrument of an entry. state is
// the plugin's stored state, empty at first.
func runPlugin(ctx context.Context, src Source, d Detector, e Entry, s Snapshot, state string) (Output, error) {
	runner, ok := src.(PluginSource)
	if !ok {
		return Output{}, errors.New("plugin detectors cannot run here")
	}
	prev := json.RawMessage("null")
	if state != "" {
		prev = json.RawMessage(state)
	}
	params := json.RawMessage(d.Params)
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	long := s.Long
	if long == nil {
		long = &Long{M5: s.M5, H1: s.H1}
	}
	input, err := json.Marshal(plugin.DetectorInput{Watch: plugin.Watch{Entry: e.ID, Instrument: s.Instrument, Params: params, State: prev,
		LastPrice: s.Last, SinceMS: s.Since, NowMS: s.Now.UnixMilli(), Held: e.Held, Tags: e.Tags, M5: pluginBars(long.M5), H1: pluginBars(long.H1), Indicators: long.Indicators}})
	if err != nil {
		return Output{}, err
	}
	raw, err := runner.Detect(ctx, d.Plugin, input)
	if err != nil {
		return Output{}, err
	}
	return pluginOutput(d, e, s, raw, state)
}

// pluginOutput checks a plugin's result and turns it into alerts and the
// state to keep. A result that breaks a limit is rejected whole.
func pluginOutput(d Detector, e Entry, s Snapshot, raw json.RawMessage, state string) (Output, error) {
	var res plugin.DetectorOutput
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&res) != nil {
		return Output{}, errors.New("invalid detector result: expected events and state")
	}
	if len(res.Events) > maxPluginEvents {
		return Output{}, fmt.Errorf("invalid detector result: more than %d events", maxPluginEvents)
	}
	out := Output{State: state}
	if res.State != nil && string(*res.State) != "null" {
		var obj map[string]json.RawMessage
		compact := new(bytes.Buffer)
		if json.Unmarshal(*res.State, &obj) != nil || obj == nil || json.Compact(compact, *res.State) != nil || compact.Len() > maxPluginState {
			return Output{}, fmt.Errorf("invalid detector result: state must be an object up to %d bytes", maxPluginState)
		}
		out.State = compact.String()
	}
	for i, ev := range res.Events {
		bad := func(what string) (Output, error) {
			return Output{}, fmt.Errorf("invalid detector result: events[%d].%s", i, what)
		}
		switch {
		case !pluginKind.MatchString(ev.Kind):
			return bad("kind")
		case !pluginKey.MatchString(ev.Key):
			return bad("key")
		case ev.Severity != "" && ev.Severity != Info && ev.Severity != Action:
			return bad("severity")
		case ev.Message == "" || !utf8.ValidString(ev.Message) || utf8.RuneCountInString(ev.Message) > maxPluginText ||
			strings.ContainsFunc(ev.Message, func(r rune) bool { return r < 0x20 || r == 0x7f }):
			return bad("message")
		case ev.CooldownMinutes < 0 || time.Duration(ev.CooldownMinutes)*time.Minute > maxCooldown:
			return bad("cooldown_minutes")
		}
		data := "{}"
		if len(ev.Data) > 0 && string(ev.Data) != "null" {
			var obj map[string]json.RawMessage
			compact := new(bytes.Buffer)
			if json.Unmarshal(ev.Data, &obj) != nil || obj == nil || json.Compact(compact, ev.Data) != nil || compact.Len() > maxPluginData {
				return bad("data")
			}
			data = compact.String()
		}
		sev := ev.Severity
		if d.Severity != "" {
			sev = d.Severity
		}
		if sev == "" {
			sev = Info
		}
		cool := cooldown
		if ev.CooldownMinutes > 0 {
			cool = time.Duration(ev.CooldownMinutes) * time.Minute
		}
		out.Alerts = append(out.Alerts, Alert{Entry: e.ID, Instrument: s.Instrument, Detector: d.String(), Kind: ev.Kind, Severity: sev,
			Message: ev.Message, Data: data, Key: e.ID + ":" + PluginDetector + ":" + d.Plugin + ":" + s.Instrument + ":" + ev.Key, Cooldown: cool})
	}
	return out, nil
}

// deepM5 is what fits the plugins' input schemas: 200 candles with the one
// in progress.
const deepM5 = 199

// deepen reads the longer history of the plugin detectors. A pair without
// it, such as a new listing, keeps the ordinary one, without indicators.
func deepen(ctx context.Context, src Source, s Snapshot) (*Long, error) {
	l := &Long{M5: s.M5, H1: s.H1, Indicators: map[string]plugin.WatchIndicatorSet{}}
	for _, f := range []struct {
		frame string
		now   Bar
		keep  int
		to    *[]Bar
	}{{"5m", s.M5[len(s.M5)-1], deepM5, &l.M5}, {"1h", s.H1[len(s.H1)-1], indicators.Window, &l.H1}} {
		filled, err := grid(ctx, src, s.Instrument, f.frame, indicators.Window, s.Now)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			continue
		}
		*f.to = append(append([]Bar{}, tail(filled, f.keep)...), f.now)
		// Indicators want real candles: a filled slot is no price.
		closed, err := src.Window(ctx, s.Instrument, f.frame, indicators.Window, s.Now)
		if err != nil || len(closed) != indicators.Window {
			continue
		}
		list := make([]indicators.Bar, len(closed))
		for i, b := range closed {
			list[i] = indicators.Bar{OpenMS: b.OpenMS, High: b.High, Low: b.Low, Close: b.Close, VolumeUSDT: b.VolumeQuote}
		}
		done, ok := indicators.At(list)
		current, ok2 := indicators.Provisional(list, s.Last)
		if ok && ok2 {
			l.Indicators[f.frame] = plugin.WatchIndicatorSet{Closed: indicators.Rounded(done), Current: indicators.Rounded(current)}
		}
	}
	return l, nil
}
