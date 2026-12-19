package okx

import (
	"fmt"
	"net/http"
	"testing"
)

func TestBatchPartialResponse(t *testing.T) {
	req := []OrderRequest{{InstID: "BTC-USDT", ClOrdID: "a"}, {InstID: "BTC-USDT", ClOrdID: "b"}}
	m, c := newMock(t, Options{})
	if _, err := c.PlaceBatchOrders(t.Context(), req); err != ErrTradingDisabled || len(m.calls) > 0 {
		t.Fatal(err)
	}
	m, c = newMock(t, Options{Trading: true})
	m.handle = func(w http.ResponseWriter, r *http.Request, body string) bool {
		if r.URL.Path != batchPath {
			return false
		}
		if r.Header.Get("expTime") == "" || r.Header.Get("OK-ACCESS-SIGN") == "" || body[0] != '[' {
			t.Error("missing signature, expiry or array")
		}
		fmt.Fprint(w, `{"code":"2","data":[{"clOrdId":"a","sCode":"0","ordId":"23"},{"clOrdId":"b","sCode":"51008","sMsg":"insufficient balance"}]}`)
		return true
	}
	rows, err := c.PlaceBatchOrders(t.Context(), req)
	if err != nil || len(rows) != 2 || rows[0].OrdID != "23" || rows[1].SCode != "51008" {
		t.Fatal(rows, err)
	}
	req[1].ClOrdID = "a"
	if _, err := c.PlaceBatchOrders(t.Context(), req); err == nil || m.count("POST "+batchPath) != 1 {
		t.Fatal(err, m.calls)
	}
}
