// Package plugintest exercises the SDK and a plugin handler without a server.
package plugintest

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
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

// RunMarket runs a market plugin through the protocol, with market written as
// MarketFile in a temporary working directory. It returns the result, or an
// error carrying the plugin's error reply.
func RunMarket[I, O any](t *testing.T, id string, fn func(I, plugin.Market) (O, error), input I, market plugin.Market) (O, error) {
	t.Helper()
	var result O
	t.Chdir(t.TempDir())
	raw, err := json.Marshal(market)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plugin.MarketFile, raw, 0400); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(plugin.Request{ID: id, Protocol: plugin.Protocol, Data: data, Market: plugin.MarketFile})
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := plugin.HandleMarket(bytes.NewReader(request), &output, id, fn); err != nil {
		t.Fatal(err)
	}
	var response plugin.Response
	if json.Unmarshal(output.Bytes(), &response) != nil || response.ID != id || (response.Error == nil) == (response.Result == nil) {
		t.Fatal("invalid reply")
	}
	if response.Error != nil {
		return result, errors.New(string(response.Error))
	}
	if err := json.Unmarshal(response.Result, &result); err != nil {
		t.Fatal(err)
	}
	// A plain request, without market data, is refused.
	plain, _ := json.Marshal(plugin.Request{ID: id, Protocol: plugin.Protocol, Data: data})
	output.Reset()
	if err := plugin.HandleMarket(bytes.NewReader(plain), &output, id, fn); err == nil || output.Len() != 0 {
		t.Fatal("market plugin accepted a request without market data")
	}
	return result, nil
}

// RunDetector runs a detector plugin through the protocol on one pass. It
// returns the result, or an error carrying the plugin's error reply.
func RunDetector[P any](t *testing.T, id string, fn func(plugin.Watch, P) (plugin.DetectorOutput, error), w plugin.Watch) (plugin.DetectorOutput, error) {
	t.Helper()
	var result plugin.DetectorOutput
	data, err := json.Marshal(plugin.DetectorInput{Watch: w})
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(plugin.Request{ID: id, Protocol: plugin.Protocol, Data: data})
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	if err := plugin.HandleDetector(bytes.NewReader(request), &output, id, fn); err != nil {
		t.Fatal(err)
	}
	var response plugin.Response
	if json.Unmarshal(output.Bytes(), &response) != nil || response.ID != id || (response.Error == nil) == (response.Result == nil) {
		t.Fatal("invalid reply")
	}
	if response.Error != nil {
		return result, errors.New(string(response.Error))
	}
	dec := json.NewDecoder(bytes.NewReader(response.Result))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&result); err != nil {
		t.Fatal(err)
	}
	return result, nil
}
