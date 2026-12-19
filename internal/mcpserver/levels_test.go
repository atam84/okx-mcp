package mcpserver

import (
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func zoneFixture() []ClosedCandle {
	bars := make([]ClosedCandle, 50)
	for i := range bars {
		bars[i] = ClosedCandle{Low: "99", High: "101", Close: "100", CloseTime: testNow.Add(time.Duration(i-49) * time.Minute)}
	}
	return bars
}

func TestSpotLevels(t *testing.T) {
	bars := zoneFixture()
	bars[2].Low, bars[3].Low, bars[7].Low = "90.18", "90.18", "90"
	bars[14].Low, bars[18].Low = "95", "95"
	bars[20].High, bars[25].High = "105", "105.2"
	bars[48].Low, bars[49].High = "95", "105"
	support, resistance := priceZones(bars, true), priceZones(bars, false)
	if len(support) != 2 || support[0].Low != "95" || support[0].Tests != 2 || support[0].DistancePct != "5" || support[1].Low != "90" || support[1].DistancePct != "9.82" || support[1].Tests != 2 || !support[1].First.Equal(bars[3].CloseTime) || !support[1].Confirmed.Equal(bars[9].CloseTime) {
		t.Fatal(support)
	}
	if len(resistance) != 1 || resistance[0].DistancePct != "5" || resistance[0].Tests != 2 || !resistance[0].Last.Equal(bars[25].CloseTime) {
		t.Fatal(resistance)
	}
	bars[49].Close = "90.1"
	if zones := priceZones(bars, true); len(zones) != 1 || zones[0].DistancePct != "0" {
		t.Fatal(zones)
	}
	bars[49].Close = "106"
	if zones := priceZones(bars, false); len(zones) != 0 {
		t.Fatal(zones)
	}
}
func TestSpotLevelsBoundedZone(t *testing.T) {
	bars := zoneFixture()
	bars[3].Low, bars[10].Low, bars[20].Low = "90", "90.18", "90.19"
	if zones := priceZones(bars, true); len(zones) != 1 || zones[0].Tests != 2 || zones[0].High != "90.18" {
		t.Fatal(zones)
	}
}

func TestSpotLevelsMCP(t *testing.T) {
	t.Setenv("OKX_CANDLES_DIR", t.TempDir())
	ex := newFake()
	ex.candles = func(id, frame string, after int64, limit int) ([]okx.Candle, error) {
		bars, err := flatHistory(id, frame, after, limit)
		bars[3].Low, bars[9].Low = "8", "8.01"
		return bars, err
	}
	cs := connect(t, ex, Options{CredentialsErr: okx.ErrNoCredentials})
	args := map[string]any{"instrument": "BTC-USDT", "timeframe": "1m", "limit": 50}
	for _, offline := range []bool{false, true} {
		args["offline"] = offline
		r, msg := call[SpotLevels](t, cs, "get_spot_levels", args)
		if msg != "" || len(r.Supports) != 1 || r.Supports[0].High != "8.01" || len(r.Resistances) != 0 || r.Resistances == nil || r.Window.Count != 50 || ex.callCount("HistoryCandles 1m") != 1 {
			t.Fatal(r, msg)
		}
	}
}
