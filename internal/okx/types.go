package okx

import (
	"encoding/json"
	"errors"
)

// Text decodes a JSON string, number or boolean into its text form. OKX sends
// almost every value as a string, but a few fields as numbers or booleans,
// and a type change in one field must not fail a whole response.
type Text string

func (t *Text) UnmarshalJSON(b []byte) error {
	switch {
	case string(b) == "null":
		*t = ""
	case len(b) > 0 && b[0] == '"':
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*t = Text(s)
	case string(b) == "true" || string(b) == "false":
		*t = Text(b)
	default:
		var n json.Number
		if err := json.Unmarshal(b, &n); err != nil {
			return errors.New("expected a string, number or boolean")
		}
		*t = Text(n)
	}
	return nil
}

// Instrument types as OKX names them.
const (
	InstSpot    = "SPOT"
	InstMargin  = "MARGIN"
	InstSwap    = "SWAP"
	InstFutures = "FUTURES"
	InstOption  = "OPTION"
)
