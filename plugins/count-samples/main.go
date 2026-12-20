// Command count-samples is an offline example of the local plugin protocol.
package main

import (
	"encoding/json"
	"errors"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "count-samples"

type input struct {
	Samples []json.RawMessage `json:"samples"`
}
type output struct {
	Count int `json:"count"`
}

func analyze(in input) (output, error) {
	if in.Samples == nil {
		return output{}, errors.New("a samples array is required")
	}
	return output{Count: len(in.Samples)}, nil
}

func main() { plugin.Main(id, analyze) }
