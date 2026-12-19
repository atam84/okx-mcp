package okx

import (
	"fmt"
	"net/http"
	"testing"
)

func TestTrailingNeverRetries(t *testing.T) {
	m, c := newMock(t, Options{Trading: true})
	m.handle = func(w http.ResponseWriter, r *http.Request, body string) bool {
		if r.URL.Path != "/api/v5/trade/order-algo" {
			return false
		}
		if body != `{"callbackSpread":"2","activePx":"200","instId":"ETH-USDT","tdMode":"cash","side":"sell","ordType":"move_order_stop","sz":"1"}` {
			t.Errorf("payload %s", body)
		}
		fmt.Fprint(w, `{"code":"50102","data":[]}`)
		return true
	}
	_, err := c.PlaceAlgoOrder(t.Context(), AlgoOrderRequest{InstID: "ETH-USDT", TdMode: "cash", Side: "sell", OrdType: "move_order_stop", Sz: "1", CallbackSpread: "2", ActivePx: "200"})
	if err == nil || m.count("POST /api/v5/trade/order-algo") != 1 {
		t.Fatal(err, m.calls)
	}
}
