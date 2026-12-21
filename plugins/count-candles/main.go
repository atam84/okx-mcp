// Command count-candles is an example of a plugin that receives public market
// data from the core: it counts what it was given.
package main

import (
	"errors"
	"sort"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "count-candles"

// input holds only the reserved fields that the core reads to collect data.
type input struct {
	Instruments []string `json:"instruments,omitempty"`
	Top         *int     `json:"top,omitempty"`
	Days        *int     `json:"days,omitempty"`
	AsOf        string   `json:"as_of,omitempty"`
	Offline     bool     `json:"offline,omitempty"`
}

type series struct {
	Timeframe string `json:"timeframe"`
	Candles   int    `json:"candles"`
	Missing   int    `json:"missing"`
	Fetched   int    `json:"fetched"`
}

type output struct {
	AsOf        string   `json:"as_of"`
	Days        int      `json:"days"`
	Instruments int      `json:"instruments"`
	Unavailable int      `json:"unavailable"`
	Candles     int      `json:"candles"`
	Series      []series `json:"series"`
}

func analyze(_ input, m plugin.Market) (output, error) {
	if m.AsOf.IsZero() {
		return output{}, errors.New("market data without a decision time")
	}
	out := output{AsOf: m.AsOf.UTC().Format("2006-01-02T15:04:05Z"), Days: m.Days, Instruments: len(m.Instruments), Unavailable: len(m.Unavailable), Series: []series{}}
	totals := map[string]*series{}
	for _, row := range m.Instruments {
		for frame, s := range row.Candles {
			t := totals[frame]
			if t == nil {
				t = &series{Timeframe: frame}
				totals[frame] = t
			}
			t.Candles += len(s.Bars)
			t.Missing += s.Missing
			t.Fetched += s.Fetched
			out.Candles += len(s.Bars)
		}
	}
	for _, t := range totals {
		out.Series = append(out.Series, *t)
	}
	sort.Slice(out.Series, func(i, j int) bool { return out.Series[i].Timeframe < out.Series[j].Timeframe })
	return out, nil
}

func main() { plugin.MainMarket(id, analyze) }
