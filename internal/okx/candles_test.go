package okx

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHistoryCandlesPublic(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		valid     bool
	}{
		{"closed", `["1800000000000","1","2","0.5","1.1","42","30","45.123456789","1"]`, true},
		{"open", `[1800000000000,1,2,0.5,1.1,42,30,45.123456789,0]`, true},
		{"missing confirmation", `["1800000000000","1","2","0.5","1.1","42","30","45"]`, false},
		{"invalid flag", `["1800000000000","1","2","0.5","1.1","42","30","45","2"]`, false},
		{"invalid timestamp", `["bad","1","2","0.5","1.1","42","30","45","1"]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.RequestURI() != "/api/v5/market/history-candles?after=1800003600000&bar=1H&instId=ETH-USDT&limit=300" || r.Header.Get("OK-ACCESS-KEY") != "" || r.Header.Get("OK-ACCESS-SIGN") != "" {
					t.Errorf("unexpected candle request: %s %s", r.Method, r.URL)
				}
				fmt.Fprintf(w, `{"code":"0","data":[%s]}`, tc.row)
			}))
			defer server.Close()
			client := newClient(server.URL, server.Client(), Options{Auth: &Auth{APIKey: "unused", Secret: "unused", Passphrase: "unused"}})
			rows, err := client.HistoryCandles(t.Context(), "ETH-USDT", "1H", 1800003600000, 300)
			if !tc.valid {
				if err == nil {
					t.Fatal("invalid row accepted")
				}
				return
			}
			if err != nil || len(rows) != 1 || rows[0] != (Candle{OpenMS: 1800000000000, Open: "1", High: "2", Low: "0.5", Close: "1.1", Volume: "42", QuoteVolume: "45.123456789", Confirmed: tc.name == "closed"}) {
				t.Fatalf("decoded candles: %+v %v", rows, err)
			}
		})
	}
}
