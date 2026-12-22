package pluginmanager

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/atam84/okx-mcp/sdk/go"
)

// WatchDetector is the capability of a plugin that the watch service runs
// as a detector (PL-05).
const WatchDetector = plugin.WatchDetector

// detector finds an enabled plugin that declares the watch-detector
// capability.
func (m Manager) detector(id string) (Entry, error) {
	c, err := m.Catalog()
	if err != nil {
		return Entry{}, err
	}
	e, err := c.Find(id)
	if err != nil {
		return Entry{}, err
	}
	if e.Manifest == nil || !slices.Contains(e.Manifest.Capabilities, WatchDetector) {
		return Entry{}, errors.New("plugin " + id + " does not declare the watch-detector capability")
	}
	if e.Status != "Enabled" {
		return Entry{}, errors.New("plugin " + id + " is not enabled, check plugins validate and local approval")
	}
	return e, nil
}

// CheckDetector checks, when a watch entry is added, that plugin id can run
// as a detector with these parameters: enabled after local approval,
// declaring the watch-detector capability, and its input schema accepting
// the parameters in a pass without candles.
func (m Manager) CheckDetector(id string, params json.RawMessage) error {
	e, err := m.detector(id)
	if err != nil {
		return err
	}
	if len(params) == 0 {
		params = json.RawMessage("{}")
	}
	sample, err := json.Marshal(plugin.DetectorInput{Watch: plugin.Watch{Entry: "check", Instrument: "BTC-USDT", Params: params,
		State: json.RawMessage("null"), LastPrice: 1, M5: []plugin.Bar{}, H1: []plugin.Bar{}}})
	if err != nil {
		return err
	}
	if _, _, err := e.input(sample, false); err != nil {
		return errors.New("params for " + id + ": " + err.Error())
	}
	return nil
}

// Detect runs a detector plugin on one pass of the watch. The result
// satisfies the plugin's output schema; the watch checks the events.
func (m Manager) Detect(ctx context.Context, id string, input []byte) (json.RawMessage, error) {
	e, err := m.detector(id)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(e.Manifest.Capabilities, plugin.WatchIndicators) {
		if input, err = withoutIndicators(input); err != nil {
			return nil, err
		}
	}
	return m.RunListed(ctx, e, input)
}

// withoutIndicators removes the indicators from a pass: a plugin built
// before they existed refuses a field it does not know.
func withoutIndicators(input []byte) ([]byte, error) {
	var pass struct {
		Watch map[string]json.RawMessage `json:"watch"`
	}
	if err := json.Unmarshal(input, &pass); err != nil {
		return nil, err
	}
	delete(pass.Watch, "indicators")
	return json.Marshal(pass)
}
