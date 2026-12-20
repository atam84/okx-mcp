// Package plugintest exercises the SDK and a plugin handler without a server.
package plugintest

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go"
)

// Check verifies a successful round trip, refusal of a different target
// and protocol, and rejection of ambiguous or concatenated requests.
func Check[I, O any](t *testing.T, id string, fn func(I) (O, error), input I, want O) {
	t.Helper()
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	req := plugin.Request{ID: id, Protocol: plugin.Protocol, Data: data}
	request, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := plugin.Handle(bytes.NewReader(request), &output, id, fn); err != nil {
		t.Fatal(err)
	}
	var response plugin.Response
	if json.Unmarshal(output.Bytes(), &response) != nil || response.Protocol != req.Protocol || response.ID != id || response.Error != nil || response.Result == nil {
		t.Fatal("invalid successful reply")
	}
	var result O
	if err := json.Unmarshal(response.Result, &result); err != nil || !reflect.DeepEqual(result, want) {
		t.Fatalf("result %#v, expected %#v (%v)", result, want, err)
	}
	req.Protocol = "0.0"
	wrongVersion, _ := json.Marshal(req)
	req.Protocol = plugin.Protocol
	req.ID = id + "-other"
	wrongID, _ := json.Marshal(req)
	for _, bad := range [][]byte{wrongID, wrongVersion, append(bytes.Clone(request), '{', '}'), append([]byte(`{"id":"duplicate",`), request[1:]...)} {
		output.Reset()
		if err := plugin.Handle(bytes.NewReader(bad), &output, id, fn); err == nil || output.Len() != 0 {
			t.Fatal("accepted invalid request")
		}
	}
}
