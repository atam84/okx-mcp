package okx

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
)

func TestLeverageClientGuards(t *testing.T) {
	const id = "BTC-USDT-SWAP"
	for _, opts := range []Options{{Trading: true}, {MaxLeverage: 3}, {Trading: true, MaxLeverage: 2}} {
		m, c := newMock(t, opts)
		_, err := c.SetLeverage(t.Context(), id, "", 3)
		if err == nil || !opts.Trading && !errors.Is(err, ErrTradingDisabled) || len(m.calls) != 0 {
			t.Fatal(err, m.calls)
		}
	}
	m, c := newMock(t, Options{Trading: true, MaxLeverage: 3})
	for _, r := range []Leverage{
		{InstID: id, Mode: "cross", Value: "2"},
		{InstID: id, Mode: "isolated", Value: "0"},
		{InstID: "BTC-USD-SWAP", Mode: "isolated", Value: "1"},
		{InstID: id, Mode: "isolated", Value: "2", Side: "both"},
	} {
		if err := c.call(t.Context(), "POST", leveragePath, nil, r, nil); err == nil || len(m.calls) != 0 {
			t.Fatal(r, err)
		}
	}
}

func TestLeverageSignedRequests(t *testing.T) {
	const id = "BTC-USDT-SWAP"
	m, c := newMock(t, Options{Trading: true, Demo: true, MaxLeverage: 3})
	m.handle = func(w http.ResponseWriter, r *http.Request, body string) bool {
		if r.URL.Path == "/api/v5/public/time" {
			return false
		}
		if r.Header.Get("OK-ACCESS-SIGN") == "" || r.Header.Get("x-simulated-trading") != "1" {
			t.Error("missing signature or demo header")
		}
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET /api/v5/account/leverage-info?instId=BTC-USDT-SWAP&mgnMode=isolated":
		case "POST /api/v5/account/set-leverage":
			if body != `{"instId":"BTC-USDT-SWAP","mgnMode":"isolated","lever":"3"}` {
				t.Error(body)
			}
		default:
			t.Error(r.URL)
		}
		fmt.Fprint(w, `{"code":"0","data":[{"instId":"BTC-USDT-SWAP","mgnMode":"isolated","posSide":"net","lever":"3"}]}`)
		return true
	}
	rows, err := c.Leverage(t.Context(), id)
	if err != nil || len(rows) != 1 || rows[0].Value != "3" {
		t.Fatal(rows, err)
	}
	if _, err := c.SetLeverage(t.Context(), id, "", 3); err != nil {
		t.Fatal(err)
	}
}

func TestLeverageNoRetry(t *testing.T) {
	for _, data := range []string{`{"code":"50102","data":[]}`, `{"code":"0","data":[]}`, `{"code":"0","data":[{"instId":"ETH-USDT-SWAP","mgnMode":"cross"}]}`} {
		m, c := newMock(t, Options{Trading: true, MaxLeverage: 3})
		m.handle = func(w http.ResponseWriter, r *http.Request, body string) bool {
			if r.URL.Path != leveragePath {
				return false
			}
			fmt.Fprint(w, data)
			return true
		}
		if _, err := c.SetLeverage(t.Context(), "BTC-USDT-SWAP", "long", 3); err == nil || m.count("POST "+leveragePath) != 1 {
			t.Fatal(err, m.calls)
		}
	}
}
