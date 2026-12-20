package main

import (
	"encoding/json"
	"testing"

	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

func TestSamples(t *testing.T) {
	for raw, n := range map[string]int{`[]`: 0, `[1,2,3]`: 3, `[null,{},[1,2],false,""]`: 5} {
		var in input
		if err := json.Unmarshal([]byte(raw), &in.Samples); err != nil {
			t.Fatal(err)
		}
		plugintest.Check(t, id, analyze, in, output{Count: n})
	}
	if _, err := analyze(input{}); err == nil {
		t.Fatal("missing array accepted")
	}
}
