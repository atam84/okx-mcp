package main

import (
	"testing"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
	"github.com/atam84/okx-mcp/sdk/go/plugintest"
)

func TestCount(t *testing.T) {
	at := time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC)
	bars := func(n int) plugin.Series {
		s := plugin.Series{Missing: 2, Fetched: 1}
		for i := range n {
			s.Bars = append(s.Bars, plugin.Bar{OpenMS: at.Add(time.Duration(i-n) * time.Hour).UnixMilli(), Open: 1, High: 2, Low: 0.5, Close: 1.5, VolumeUSDT: 10})
		}
		return s
	}
	m := plugin.Market{AsOf: at, Days: 2, Instruments: []plugin.MarketInstrument{
		{Instrument: "OP-USDT", Base: "OP", Candles: map[string]plugin.Series{"1h": bars(48), "1d": bars(2)}},
		{Instrument: "SOL-USDT", Base: "SOL", Candles: map[string]plugin.Series{"1h": bars(46)}},
	}, Unavailable: []plugin.Unavailable{{Instrument: "NOPE-USDT", Reason: "unknown_instrument"}}}
	got, err := plugintest.RunMarket(t, id, analyze, input{Instruments: []string{"OP-USDT", "SOL-USDT", "NOPE-USDT"}}, m)
	want := output{AsOf: "2026-12-21T17:00:00Z", Days: 2, Instruments: 2, Unavailable: 1, Candles: 96,
		Series: []series{{"1d", 2, 2, 1}, {"1h", 94, 4, 2}}}
	if err != nil || got.Candles != want.Candles || len(got.Series) != 2 || got.Series[0] != want.Series[0] || got.Series[1] != want.Series[1] || got.AsOf != want.AsOf || got.Unavailable != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := analyze(input{}, plugin.Market{}); err == nil {
		t.Fatal("accepted market data without a time")
	}
}
