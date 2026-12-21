package plugin_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
