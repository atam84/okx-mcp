package okx

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestFeeRatesSignedRead(t *testing.T) {
	m, c := newMock(t, Options{})
	m.handle = func(w http.ResponseWriter, r *http.Request, _ string) bool {
		if r.URL.Path == "/api/v5/public/time" {
			return false
		}
		if r.Header.Get("OK-ACCESS-SIGN") == "" {
			t.Error("unsigned fee request")
		}
		switch r.URL.RequestURI() {
		case "/api/v5/account/trade-fee?instId=BTC-USDT&instType=SPOT":
			fmt.Fprint(w, `{"code":"0","data":[{"instType":"SPOT","level":"Lv1","maker":"-0.0008","taker":"-0.001","makerUSDC":"-0.0008","takerUSDC":"-0.001","feeGroup":[{"groupId":"1","maker":"-0.0008","taker":"-0.001"}],"ts":"1797672011902"}]}`)
		case "/api/v5/account/trade-fee?instFamily=BTC-USDT&instType=SWAP":
			fmt.Fprint(w, `{"code":"0","data":[{"instType":"SPOT","level":"Lv1"}]}`)
		default:
			t.Error(r.URL)
		}
		return true
	}
	f, err := c.FeeRates(t.Context(), InstSpot, "BTC-USDT", "")
	if err != nil || f.Level != "Lv1" || f.Taker != "-0.001" || len(f.Groups) != 1 || f.Groups[0].GroupID != "1" || f.Ts != "1797672011902" {
		t.Fatal(f, err)
	}
	if _, err = c.FeeRates(t.Context(), InstSwap, "", "BTC-USDT"); err == nil {
		t.Fatal("accepted a row of another instrument type")
	}
	for _, q := range [][3]string{{InstFutures, "", ""}, {InstSpot, "BTC-USDT-SWAP", ""}, {InstSwap, "", "BTC-USD"}, {InstSwap, "BTC-USDT-SWAP", ""}, {InstSpot, "", "BTC-USDT"}} {
		if _, err = c.FeeRates(t.Context(), q[0], q[1], q[2]); err == nil {
			t.Fatal("accepted", q)
		}
	}
	if m.count("GET /api/v5/account/trade-fee") != 2 {
		t.Fatal(m.calls)
	}
}

// Only successful signed requests count as key use.
func TestOnSignedHook(t *testing.T) {
	var uses []bool
	m, c := newMock(t, Options{OnSigned: func(_ time.Time, write bool) { uses = append(uses, write) }})
	if _, err := c.Balance(t.Context()); err != nil {
		t.Fatal(err)
	}
	m.handle = func(w http.ResponseWriter, r *http.Request, _ string) bool {
		switch r.URL.Path {
		case "/api/v5/public/time":
			return false
		case "/api/v5/public/instruments":
			fmt.Fprint(w, `{"code":"0","data":[]}`)
		default:
			fmt.Fprint(w, `{"code":"50113","msg":"invalid sign","data":[]}`)
		}
		return true
	}
	if _, err := c.Instruments(t.Context(), InstSpot); err != nil || len(uses) != 1 || uses[0] {
		t.Fatal(uses, err)
	}
	if _, err := c.Balance(t.Context()); err == nil || len(uses) != 1 {
		t.Fatal(uses, err)
	}
}
