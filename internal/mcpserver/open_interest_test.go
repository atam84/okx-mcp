package mcpserver

import (
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func oiPoint(age time.Duration, qty okx.Text) okx.OpenInterest {
	return okx.OpenInterest{Ts: ms(testNow.Add(-age)), Contracts: qty, Coin: "4.2", USD: "123.45"}
}

func TestOpenInterestPublic(t *testing.T) {
	for _, trading := range []bool{false, true} {
		ex := newFake()
		ex.interest = oiPoint(0, "1.5")
		ex.interestHistory = []okx.OpenInterest{oiPoint(time.Hour, "2.1"), oiPoint(2*time.Hour, "2")}
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: okx.ErrNoCredentials})
		r, msg := call[InterestReport](t, cs, "get_open_interest", map[string]any{"instrument": " btc-usdt-swap ", "period": "1H", "limit": 2})
		if msg != "" || r.Instrument != "BTC-USDT-SWAP" || r.Coin != "BTC" || len(r.History) != 2 || r.History[0].Contracts != "2" || !r.Complete || r.Change != "-0.5" || r.ChangePct == nil || *r.ChangePct != "-25" || r.Current.Coin != "4.2" {
			t.Fatal(r, msg)
		}
		if ex.callCount("OpenInterestHistory BTC-USDT-SWAP 1H 2") != 1 || ex.callCount("OpenInterest SWAP BTC-USDT-SWAP") != 1 || len(ex.calls) != 2 {
			t.Fatal(ex.calls)
		}
		r, msg = call[InterestReport](t, cs, "get_open_interest", map[string]any{"instrument": "BTC-USD-270326", "limit": 0})
		if msg != "" || r.InstrumentType != "FUTURES" || r.History == nil || len(r.History) != 0 || r.Change != "" || ex.callCount("OpenInterest FUTURES BTC-USD-270326") != 1 || len(ex.calls) != 3 {
			t.Fatal(r, msg, ex.calls)
		}
	}
}

func TestOpenInterestValidation(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{})
	for _, args := range []map[string]any{
		{"instrument": "BTC-USDT"}, {"instrument": "BTC-USD-260230"}, {"instrument": "BTC-USD-270326-123-C"},
		{"instrument": "BTC-USD-SWAP", "period": "1m"}, {"instrument": "BTC-USD-SWAP", "limit": 101}, {"instrument": "BTC-USD-SWAP", "limit": -1},
	} {
		if _, msg := call[InterestReport](t, cs, "get_open_interest", args); msg == "" || len(ex.calls) != 0 {
			t.Fatal(args, msg, ex.calls)
		}
	}
}
func TestInterestDataQuality(t *testing.T) {
	for _, tc := range []struct {
		history []okx.OpenInterest
		valid   bool
	}{
		{nil, true}, {[]okx.OpenInterest{oiPoint(time.Hour, "0"), oiPoint(10*time.Minute, "1")}, true},
		{[]okx.OpenInterest{oiPoint(time.Hour, "-1")}, false},
		{[]okx.OpenInterest{oiPoint(time.Hour, "2"), oiPoint(time.Hour, "1")}, false},
		{[]okx.OpenInterest{oiPoint(-time.Hour, "2")}, false},
		{[]okx.OpenInterest{{Ts: "bad", Contracts: "1", Coin: "2", USD: "3"}}, false},
	} {
		ex := newFake()
		ex.interest = oiPoint(0, "3")
		ex.interestHistory = tc.history
		cs := connect(t, ex, Options{})
		r, msg := call[InterestReport](t, cs, "get_open_interest", map[string]any{"instrument": "BTC-USD-SWAP", "limit": 2})
		if (msg == "") != tc.valid || r.Complete || r.ChangePct != nil {
			t.Fatal(tc, r, msg)
		}
		if tc.valid && len(tc.history) > 0 && r.Change != "3" {
			t.Fatal(r)
		}
	}
}
