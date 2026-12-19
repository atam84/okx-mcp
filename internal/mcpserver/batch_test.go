package mcpserver

import (
	"okx-mcp/internal/okx"
	"testing"
)

func TestBatchOutcomes(t *testing.T) {
	for _, scenario := range []string{"partial", "duplicate", "timeout", "missing"} {
		ex := newFake().tradeKey()
		ex.batchReply = func(req []okx.OrderRequest) []okx.OrderAck {
			a := okx.OrderAck{ClOrdID: req[0].ClOrdID, OrdID: "45", SCode: "0"}
			b := okx.OrderAck{ClOrdID: req[1].ClOrdID, SCode: "51008", SMsg: "insufficient funds"}
			switch scenario {
			case "duplicate":
				return []okx.OrderAck{a, a, b}
			case "missing":
				return []okx.OrderAck{a}
			case "timeout":
				return nil
			}
			return []okx.OrderAck{b, a}
		}
		if scenario == "timeout" {
			ex.writeErr = &okx.TransportError{Reason: "timeout"}
		}
		cs := connect(t, ex, Options{Trading: true})
		item := map[string]any{"plan": testPlan("99000"), "instrument": "BTC-USDT", "side": "buy", "order_type": "market", "size": "0.001"}
		r, msg := call[BatchResult](t, cs, "place_batch_orders", map[string]any{"orders": []any{item, item}})
		if msg != "" || len(r.Results) != 2 || r.Results[0].ClientID == r.Results[1].ClientID || ex.writes() != 1 || len(ex.batches) != 1 || ex.callCount("AccountConfig") != 1 {
			t.Fatal(scenario, r, msg, ex.calls)
		}
		want := map[string][3]int{"partial": {1, 1, 0}, "duplicate": {0, 1, 1}, "missing": {1, 0, 1}, "timeout": {0, 0, 2}}
		if [3]int{r.Accepted, r.Rejected, r.Unknown} != want[scenario] || r.Accepted == 1 && r.Results[0].OrderID != "45" || r.Rejected == 1 && r.Results[1].Code != "51008" {
			t.Fatal(scenario, r)
		}
	}
}
func TestBatchPreflight(t *testing.T) {
	ex := newFake().tradeKey()
	cs := connect(t, ex, Options{Trading: true})
	item := map[string]any{"plan": testPlan("99900"), "instrument": "BTC-USDT", "side": "buy", "order_type": "market", "size": "0.006"}
	for _, rows := range [][]any{{}, {item, item}, {item, map[string]any{"instrument": "bad"}}, make([]any, 21)} {
		if _, msg := call[BatchResult](t, cs, "place_batch_orders", map[string]any{"orders": rows}); msg == "" || ex.writes() != 0 {
			t.Fatal(msg, ex.calls)
		}
	}
}
