package mcpserver

import (
	"slices"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func TestFeeRates(t *testing.T) {
	ex := newFake()
	ex.instruments[okx.InstSpot][0].GroupID = "2"
	ex.fees = map[string]okx.FeeRates{
		"SPOT/BTC-USDT/": {InstType: "SPOT", Level: "Lv1", Maker: "-0.0008", Taker: "-0.001", MakerUSDC: "-0.0008", TakerUSDC: "-0.001",
			Groups: []okx.FeeGroup{{GroupID: "1", Maker: "-0.0008", Taker: "-0.001"}, {GroupID: "2", Maker: "0.00005", Taker: "-0.0005"}}, Ts: "1797672011902"},
		"SWAP//BTC-USDT": {InstType: "SWAP", Level: "Lv1", Maker: "-0.0002", Taker: "-0.0005", MakerU: "-0.0002", TakerU: "-0.0005"},
		"SPOT//":         {InstType: "SPOT", Level: "Lv1", Maker: "-0.0008", Taker: "-0.001"},
	}
	now := testNow
	cs := connect(t, ex, Options{Now: func() time.Time { return now }})
	r, msg := call[FeeReport](t, cs, "get_fee_rates", map[string]any{"instrument": " btc-usdt "})
	if msg != "" || r.Applicable != "group:2" || r.RoundTripTakerBps != "10" || r.Level != "Lv1" || r.Cached || r.Environment != "live" ||
		r.ObservedAt.UnixMilli() != 1797672011902 || len(r.Rates) != 4 {
		t.Fatal(r, msg)
	}
	if g := r.Rates[3]; g.Scope != "group:2" || g.MakerBps != "-0.5" || g.TakerBps != "5" {
		t.Fatal("rebate sign", g)
	}
	r, msg = call[FeeReport](t, cs, "get_fee_rates", map[string]any{"instrument": "BTC-USDT-SWAP"})
	if msg != "" || r.Applicable != "usdt_margined" || r.RoundTripTakerBps != "10" || len(r.Rates) != 1 {
		t.Fatal(r, msg)
	}
	r, msg = call[FeeReport](t, cs, "get_fee_rates", map[string]any{})
	if msg != "" || r.InstrumentType != "SPOT" || r.Applicable != "" || r.RoundTripTakerBps != "" || r.Rates[0].TakerBps != "10" {
		t.Fatal(r, msg)
	}
	// Repeated reads within a day use the cache, then refresh.
	if r, msg = call[FeeReport](t, cs, "get_fee_rates", map[string]any{"instrument": "BTC-USDT"}); msg != "" || !r.Cached || ex.callCount("FeeRates") != 3 {
		t.Fatal(r, msg, ex.calls)
	}
	now = now.Add(feeRatesTTL)
	if r, msg = call[FeeReport](t, cs, "get_fee_rates", map[string]any{"instrument": "BTC-USDT"}); msg != "" || r.Cached || ex.callCount("FeeRates") != 4 {
		t.Fatal(r, msg, ex.calls)
	}
	if !slices.Equal(ex.feeQuery, []string{"SPOT/BTC-USDT/", "SWAP//BTC-USDT", "SPOT//", "SPOT/BTC-USDT/"}) {
		t.Fatal(ex.feeQuery)
	}
	for _, bad := range []map[string]any{
		{"instrument": "BTC-USD-SWAP"}, {"instrument": "BTC-USD-270326"}, {"instrument_type": "FUTURES"},
		{"instrument": "BTC-USDT", "instrument_type": "SWAP"}, {"instrument": "DOGE-USDT"},
	} {
		if _, msg := call[FeeReport](t, cs, "get_fee_rates", bad); msg == "" {
			t.Error("accepted", bad)
		}
	}
	ex.fees["SPOT//"] = okx.FeeRates{InstType: "SPOT", Maker: "-0.08", Taker: "-0.001"}
	ex.fees["SWAP//"] = okx.FeeRates{InstType: "SWAP", MakerU: "1e-4", TakerU: "-0.0005"}
	for _, kind := range []string{"SWAP"} {
		if _, msg := call[FeeReport](t, cs, "get_fee_rates", map[string]any{"instrument_type": kind}); !strings.Contains(msg, "invalid OKX fee rate") {
			t.Error(kind, msg)
		}
	}
	if ex.writes() != 0 {
		t.Fatal("fee read wrote")
	}
}

func TestFeeRatesNeedKey(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{CredentialsErr: okx.ErrNoCredentials})
	if _, msg := call[FeeReport](t, cs, "get_fee_rates", map[string]any{"instrument": "BTC-USDT"}); msg == "" || ex.callCount("FeeRates") != 0 {
		t.Fatal(msg, ex.calls)
	}
}
