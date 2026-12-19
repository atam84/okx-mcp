package mcpserver

import (
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func TestSpotMovers(t *testing.T) {
	ex := newFake()
	ex.tickers[okx.InstSpot] = nil
	ex.instruments[okx.InstSpot] = nil
	add := func(id string, last, volume okx.Text) {
		ex.instruments[okx.InstSpot] = append(ex.instruments[okx.InstSpot], inst(okx.InstSpot, id))
		ex.tickers[okx.InstSpot] = append(ex.tickers[okx.InstSpot], okx.Ticker{InstID: id, InstType: okx.InstSpot, Ts: ms(testNow), Last: last, Open24h: "100", VolCcy24h: volume})
	}
	add("B-USDT", "105", "10")
	add("A-USDT", "105", "10")
	add("C-USDT", "105.00000000000000000001", "10")
	add("D-USDT", "50", "11")
	add("E-USDT", "99", "10")
	add("F-USDT", "100", "12")
	add("G-USDT", "200", "9.99999999999999999999")
	add("H-USDT", "0", "20")
	add("I-USDT", "500", "31")
	ex.instruments[okx.InstSpot][8].ListTime = ms(testNow.Add(-23 * time.Hour))
	add("J-USDT", "500", "31")
	ex.tickers[okx.InstSpot][9].Ts = ms(testNow.Add(-time.Minute))
	add("K-BTC", "400", "1000")
	cs := connect(t, ex, Options{CredentialsErr: okx.ErrNoCredentials})
	r, msg := call[SpotMovers](t, cs, "get_spot_movers", map[string]any{"limit": 2, "min_volume_24h_usdt": "10"})
	if msg != "" || len(r.Gainers) != 2 || r.Gainers[0].Instrument != "C-USDT" || r.Gainers[1].Instrument != "A-USDT" || len(r.Losers) != 2 || r.Losers[0].Change != "-50" || r.Losers[1].Change != "-1" || r.Eligible != 6 || r.Unchanged != 1 {
		t.Fatal(r, msg)
	}
	for _, reason := range []string{"stale_ticker", "invalid_price", "low_volume", "missing_24h_history"} {
		if r.Excluded[reason] != 1 {
			t.Fatal(reason, r)
		}
	}
	if len(ex.calls) != 2 || ex.callCount("Tickers SPOT") != 1 || ex.callCount("Instruments SPOT") != 1 {
		t.Fatal(ex.calls)
	}
}
func TestSpotMoversInvalidOrEmpty(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{})
	for _, args := range []map[string]any{{"limit": 0}, {"limit": 51}, {"min_volume_24h_usdt": "-1"}, {"min_volume_24h_usdt": "1e2"}} {
		if _, msg := call[SpotMovers](t, cs, "get_spot_movers", args); msg == "" || len(ex.calls) > 0 {
			t.Fatal(args, msg, ex.calls)
		}
	}
	r, msg := call[SpotMovers](t, cs, "get_spot_movers", nil)
	if msg != "" || r.Eligible != 0 || r.Gainers == nil || r.Losers == nil || r.Limit != 10 {
		t.Fatal(r, msg)
	}
}
