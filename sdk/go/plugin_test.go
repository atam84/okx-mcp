package plugin_test

import (
	"bytes"
	"encoding/json"
	"errors"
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
