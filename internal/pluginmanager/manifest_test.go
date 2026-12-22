package pluginmanager

import (
	"encoding/json"
	"strings"
	"testing"
)

func sample() Manifest {
	return Manifest{
		ID: "count-samples", Name: "Count Samples", Version: "1.2.0", Language: "Go", Description: "Count supplied values",
		Protocol: Protocol, CoreMin: "1.0.0-beta", CoreMax: "2.0.0", Platform: "linux/amd64", Executable: "plugin",
		SHA256: strings.Repeat("a", 64), Permissions: []string{}, InputSchema: map[string]any{"type": "object"},
		OutputSchema: map[string]any{"type": "object"}, Example: map[string]any{},
	}
}

func TestManifest(t *testing.T) {
	for _, lang := range []string{"Go", "Python", "Rust", "C++", "C#"} {
		m := sample()
		m.Language = lang
		raw, _ := json.Marshal(m)
		if got, err := parseManifest(raw); err != nil || got.Language != lang {
			t.Fatal(got, err)
		}
	}
	raw, _ := json.Marshal(sample())
	for _, field := range []string{"language", "Language", "other"} {
		if _, err := parseManifest(append([]byte(`{"`+field+`":"Go",`), raw[1:]...)); err == nil {
			t.Error(field)
		}
	}
	for _, bad := range []string{string(raw) + "{}", string(raw) + strings.Repeat(" ", maxManifest), "null", "[]", "{", string([]byte{255})} {
		if _, err := parseManifest([]byte(bad)); err == nil {
			t.Error("bad JSON accepted")
		}
	}
	for key, value := range map[string]any{
		"id": "../x", "language": "Go\tRust", "version": "1.2", "core_min": "2.0.0", "core_max_exclusive": "0.9.9",
		"protocol": "v1", "platform": "amd64", "permissions": []string{"trade"}, "executable": "../file",
		"timeout_ms": 10001, "sha256": "abc", "example": nil, "input_schema": nil, "output_schema": map[string]string{"type": "string"},
	} {
		var data map[string]any
		json.Unmarshal(raw, &data)
		data[key] = value
		b, _ := json.Marshal(data)
		if _, err := parseManifest(b); err == nil {
			t.Error(key)
		}
	}
}

func TestCompatibility(t *testing.T) {
	m := sample()
	for _, v := range []string{"1.0.0-beta", "1.0.0-beta.1", "1.0.0", "1.10.0+local"} {
		if msg := m.incompatibility(v, m.Platform); msg != "" {
			t.Error(v, msg)
		}
	}
	for _, v := range []string{"dev", "0.9.9", "1.0.0-alpha", "2.0.0", "10.0.0"} {
		if m.incompatibility(v, m.Platform) == "" {
			t.Error(v)
		}
	}
	if m.incompatibility("1.1.0", "darwin/arm64") == "" {
		t.Fatal("wrong platform")
	}
	m.Protocol = "1.1"
	if m.incompatibility("1.1.0", m.Platform) == "" {
		t.Fatal("wrong protocol")
	}
}

func TestDataRequests(t *testing.T) {
	parse := func(extra string) error {
		raw, _ := json.Marshal(sample())
		_, err := parseManifest(append([]byte(`{`+extra+`,`), raw[1:]...))
		return err
	}
	good := `"data_requests":{"universe":{"default_top":50,"max":100,"skip_assets":["USDC"]},"candles":{"timeframes":["1h","1d"],"default_days":60,"max_days":90},"tickers":true,"news":{"days":14},"unlocks":{"days":30}}`
	if err := parse(good + `,"timeout_ms":60000`); err != nil {
		t.Fatal(err)
	}
	// Only plugins fed with data may take up to 60 seconds.
	if parse(`"timeout_ms":60000`) == nil || parse(good+`,"timeout_ms":60001`) == nil {
		t.Fatal("timeout accepted")
	}
	for _, bad := range []string{
		`"data_requests":{}`,
		`"data_requests":{"universe":{"default_top":5,"max":10}}`,
		`"data_requests":{"universe":{"default_top":11,"max":10},"tickers":true}`,
		`"data_requests":{"universe":{"default_top":1,"max":101},"tickers":true}`,
		`"data_requests":{"universe":{"default_top":1,"max":10,"skip_assets":["usdc"]},"tickers":true}`,
		`"data_requests":{"universe":{"default_top":1,"max":10},"candles":{"timeframes":["1m"],"default_days":1,"max_days":1}}`,
		`"data_requests":{"universe":{"default_top":1,"max":10},"candles":{"timeframes":["1h","1h"],"default_days":1,"max_days":1}}`,
		`"data_requests":{"universe":{"default_top":1,"max":10},"candles":{"timeframes":["1h"],"default_days":5,"max_days":4}}`,
		`"data_requests":{"universe":{"default_top":1,"max":100},"candles":{"timeframes":["5m"],"default_days":30,"max_days":30}}`,
		`"data_requests":{"universe":{"default_top":1,"max":10},"news":{"days":91}}`,
		`"data_requests":{"universe":{"default_top":1,"max":10},"unlocks":{"days":0}}`,
		`"data_requests":{"universe":{"default_top":1,"max":10},"tickers":true,"books":{"depth":5}}`,
	} {
		if parse(bad) == nil {
			t.Error("accepted", bad)
		}
	}
}
