package okx

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Even with credentials and trading enabled, market data requests stay public.
func publicClient(t *testing.T, uri, data string) *Client {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RequestURI() != uri || r.Header.Get("OK-ACCESS-KEY") != "" || r.Header.Get("OK-ACCESS-SIGN") != "" || r.Header.Get("OK-ACCESS-PASSPHRASE") != "" {
			t.Errorf("unexpected public request %s %s", r.Method, r.URL)
		}
		fmt.Fprintf(w, `{"code":"0","data":%s}`, data)
	}))
	t.Cleanup(server.Close)
	return newClient(server.URL, server.Client(), Options{Auth: testAuth, Trading: true})
}

func TestOpenInterestPublic(t *testing.T) {
	const uri = "/api/v5/public/open-interest?instId=BTC-USD-270326&instType=FUTURES"
	const row = `{"instId":"BTC-USD-270326","instType":"FUTURES","oi":"2","oiCcy":"0.001","oiUsd":"100","ts":"1797672035090"}`
	for _, data := range []string{"[]", "[" + row + "," + row + "]", `[{"instId":"BTC-USD-SWAP","instType":"SWAP"}]`} {
		if _, err := publicClient(t, uri, data).OpenInterest(t.Context(), InstFutures, "BTC-USD-270326"); err == nil {
			t.Fatalf("accepted %s", data)
		}
	}
	o, err := publicClient(t, uri, "["+row+"]").OpenInterest(t.Context(), InstFutures, "BTC-USD-270326")
	if err != nil || o.Coin != "0.001" || o.USD != "100" || o.Contracts != "2" {
		t.Fatal(o, err)
	}
	const history = "/api/v5/rubik/stat/contracts/open-interest-history?instId=BTC-USD-SWAP&limit=2&period=1H"
	rows, err := publicClient(t, history, `[[1797670800000,"2.45",0.01,"123.123456789123456789"]]`).OpenInterestHistory(t.Context(), "BTC-USD-SWAP", "1H", 2)
	if err != nil || len(rows) != 1 || rows[0].Contracts != "2.45" || rows[0].Coin != "0.01" || rows[0].USD != "123.123456789123456789" {
		t.Fatal(rows, err)
	}
	if _, err := publicClient(t, history, `[["1","2","3"]]`).OpenInterestHistory(t.Context(), "BTC-USD-SWAP", "1H", 2); err == nil {
		t.Fatal("short row accepted")
	}
}
