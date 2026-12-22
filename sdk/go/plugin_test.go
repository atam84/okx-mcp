package plugin_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go"
	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

type sample struct {
	Value int `json:"value"`
}

func echo(in sample) (sample, error) { return in, nil }

func TestContract(t *testing.T) {
	plugintest.Check(t, "echo", echo, sample{3}, sample{3})
	calls := 0
	fail := func(sample) (sample, error) { calls++; return sample{}, errors.New("private message") }
	for _, data := range []string{"null", "[]", `{"value":4,"value":5}`, `{"unknown":0}`, `{"value":"text"}`, strings.Repeat(" ", plugin.MaxInput) + "{}"} {
		var out bytes.Buffer
		req := `{"protocol":"1.0","id":"echo","data":` + data + "}"
		if err := plugin.Handle(strings.NewReader(req), &out, "echo", fail); err == nil || out.Len() != 0 || calls != 0 {
			t.Fatal("invalid payload reached handler")
		}
	}
	const valid = `{"protocol":"1.0","id":"echo","data":{}}`
	var out bytes.Buffer
	if err := plugin.Handle(strings.NewReader(valid), &out, "echo", fail); err != nil {
		t.Fatal(err)
	}
	var reply plugin.Response
	if calls != 1 || json.Unmarshal(out.Bytes(), &reply) != nil || reply.Error == nil || reply.Result != nil || strings.Contains(out.String(), "private") {
		t.Fatal(out.String())
	}
	for _, value := range []any{nil, 1, map[string]any{"v": strings.Repeat("x", plugin.MaxOutput)}} {
		out.Reset()
		if err := plugin.Handle(strings.NewReader(valid), &out, "echo", func(sample) (any, error) { return value, nil }); err == nil || out.Len() != 0 {
			t.Fatal("invalid result accepted")
		}
	}
}

// A field error names the path and rule, never the message or input values.
func TestFieldError(t *testing.T) {
	const valid = `{"protocol":"1.0","id":"echo","data":{}}`
	for err, want := range map[error]string{
		plugin.Invalid("timestamp_required", "theses[%d].status_history[%d].at", 12, 0): `{"code":"invalid_field","message":"analysis rejected an input field","field":"theses[12].status_history[0].at","rule":"timestamp_required"}`,
		fmt.Errorf("wrapped: %w", plugin.Invalid("hex_suffix", "theses[0].thesis_id")):  `{"code":"invalid_field","message":"analysis rejected an input field","field":"theses[0].thesis_id","rule":"hex_suffix"}`,
		plugin.Invalid("bad rule", "x"):                                      `{"code":"analysis_failed","message":"analysis rejected the supplied data"}`,
		plugin.Invalid("value_leak", "theses[0].note=private"):               `{"code":"analysis_failed","message":"analysis rejected the supplied data"}`,
		plugin.FieldError{Field: strings.Repeat("a", 201), Rule: "too_long"}: `{"code":"analysis_failed","message":"analysis rejected the supplied data"}`,
		errors.New("private message"):                                        `{"code":"analysis_failed","message":"analysis rejected the supplied data"}`,
	} {
		var out bytes.Buffer
		if e := plugin.Handle(strings.NewReader(valid), &out, "echo", func(sample) (sample, error) { return sample{}, err }); e != nil {
			t.Fatal(e)
		}
		var reply plugin.Response
		if json.Unmarshal(out.Bytes(), &reply) != nil || string(reply.Error) != want {
			t.Fatal(out.String())
		}
	}
}

func TestMarketRequest(t *testing.T) {
	type in struct{ Days int }
	type out struct {
		Bars  int     `json:"bars"`
		Close float64 `json:"close"`
	}
	fn := func(i in, m plugin.Market) (out, error) {
		s := m.Instruments[0].Candles["1h"]
		return out{len(s.Bars) * i.Days, s.Bars[len(s.Bars)-1].Close}, nil
	}
	t.Chdir(t.TempDir())
	market := `{"as_of":"2026-12-21T17:00:00Z","instruments":[{"instrument":"OP-USDT","base":"OP","candles":{"1h":{"bars":[[1766332800000,0.25,0.3,0.2,0.2751,12345.5],[1766336400000,1,1,1,1e-7,0]]}}}],"future_field":1}`
	if err := os.WriteFile(plugin.MarketFile, []byte(market), 0400); err != nil {
		t.Fatal(err)
	}
	var w bytes.Buffer
	req := `{"protocol":"1.0","id":"probe","data":{"Days":2},"market":"market.json"}`
	if err := plugin.HandleMarket(strings.NewReader(req), &w, "probe", fn); err != nil || w.String() != `{"protocol":"1.0","id":"probe","result":{"bars":4,"close":1e-7}}`+"\n" {
		t.Fatal(w.String(), err)
	}
	m, err := plugin.ReadMarket(plugin.MarketFile)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(m.Instruments[0].Candles["1h"].Bars[0]); string(raw) != `[1766332800000,0.25,0.3,0.2,0.2751,12345.5]` {
		t.Fatal(string(raw))
	}
	for _, bad := range []string{`{"protocol":"1.0","id":"probe","data":{"Days":2}}`, `{"protocol":"1.0","id":"probe","data":{"Days":2},"market":"../market.json"}`} {
		w.Reset()
		err := plugin.HandleMarket(strings.NewReader(bad), &w, "probe", fn)
		if err == nil && !strings.Contains(w.String(), `"error"`) {
			t.Fatal("accepted", bad)
		}
	}
	// A plain plugin refuses market data it did not ask for.
	w.Reset()
	if plugin.Handle(strings.NewReader(req), &w, "probe", func(in) (out, error) { return out{}, nil }) == nil {
		t.Fatal("plain plugin accepted market data")
	}
}
