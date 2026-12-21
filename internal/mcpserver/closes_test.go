package mcpserver

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/okx"
	"okx-mcp/internal/riskstate"
)

// A sale of 0.002 BTC at 100000 USDT with a 0.2 USDT fee nets 199.8 USDT.
func closesFake() *fakeExchange {
	ex := newFake().tradeKey()
	ex.details["700"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "700", Side: "sell", OrdType: "limit", State: "filled",
		Sz: "0.002", AccFillSz: "0.002", AvgPx: "100000", Fee: "-0.2", FeeCcy: "USDT", UTime: okx.Text(strconv.FormatInt(testNow.Add(-24*3600000*1e6).UnixMilli(), 10))}
	return ex
}

func TestClosesBoundsBuysByNetProceeds(t *testing.T) {
	dir := t.TempDir()
	ex, do := tradingSession(t, closesFake(), Options{RiskDir: dir})
	buy := map[string]any{"closes": "700", "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "99000"}
	for i := 0; i < 2; i++ { // 99 + 99 = 198 <= 199.8
		r, msg := do("place_order", buy)
		if msg != "" || r.Closes != "700" {
			t.Fatal(i, msg, r)
		}
	}
	if _, msg := do("place_order", buy); !strings.Contains(msg, "above its net proceeds of 199.8") {
		t.Fatal(msg)
	}
	// Canceling the second buy without a fill releases its value.
	ex.mu.Lock()
	second := ex.details["92"]
	second.State = "canceled"
	ex.details["92"] = second
	ex.mu.Unlock()
	if _, msg := do("place_order", buy); msg != "" {
		t.Fatal(msg)
	}
	// A partly filled buy counts what it spent plus what remains open.
	ex.mu.Lock()
	first := ex.details["91"]
	first.State, first.AccFillSz, first.AvgPx = "partially_filled", "0.0005", "98000"
	ex.details["91"] = first
	ex.mu.Unlock()
	small := map[string]any{"closes": "700", "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.00001", "price": "99000"}
	// 49 spent + 49.5 open, 0, 99: 197.5, so 0.99 more fits and then 2.97 does not.
	if _, msg := do("place_order", small); msg != "" {
		t.Fatal(msg)
	}
	small["size"] = "0.00003"
	if _, msg := do("place_order", small); !strings.Contains(msg, "net proceeds") {
		t.Fatal(msg)
	}
	ledger, err := os.ReadFile(riskstate.Dir(filepath.Join(dir, "closes"), false, "1") + ".jsonl")
	if err != nil || bytes.Count(ledger, []byte("\n")) != 4 || !bytes.Contains(ledger, []byte(`"sale_order_id":"700"`)) {
		t.Fatal(err, string(ledger))
	}
	refusals, _ := os.ReadFile(filepath.Join(dir, "refusals.jsonl"))
	if bytes.Count(refusals, []byte(`"reason":"closes"`)) != 2 {
		t.Fatal(string(refusals))
	}
	if len(ex.placed) != 4 {
		t.Fatal(ex.placed)
	}
}

func TestClosesRefusals(t *testing.T) {
	ex := closesFake()
	ex.details["701"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "701", Side: "buy", State: "filled", AccFillSz: "0.002", AvgPx: "100000", UTime: ex.details["700"].UTime}
	ex.details["702"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "702", Side: "sell", State: "canceled", AccFillSz: "0", AvgPx: "", UTime: ex.details["700"].UTime}
	ex.details["703"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "703", Side: "sell", State: "filled", AccFillSz: "0.002", AvgPx: "100000",
		UTime: okx.Text(strconv.FormatInt(testNow.AddDate(0, 0, -91).UnixMilli(), 10))}
	ex.details["704"] = okx.Order{InstType: okx.InstSpot, InstID: "BTC-USDT", OrdID: "704", Side: "sell", State: "filled", AccFillSz: "0.002", AvgPx: "100000", Fee: "-0.0001", FeeCcy: "OKB", UTime: ex.details["700"].UTime}
	ex.details["705"] = okx.Order{InstType: okx.InstSpot, InstID: "ETH-BTC", OrdID: "705", Side: "sell", State: "filled", AccFillSz: "1", AvgPx: "0.05", UTime: ex.details["700"].UTime}
	_, do := tradingSession(t, ex, Options{})
	base := func(change map[string]any) map[string]any {
		m := map[string]any{"closes": "700", "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "99000"}
		for k, v := range change {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}
	for _, c := range []struct {
		change map[string]any
		want   string
	}{
		{map[string]any{"closes": "701"}, "not a Spot sell"},
		{map[string]any{"closes": "702"}, "no execution"},
		{map[string]any{"closes": "703"}, "older than 90 days"},
		{map[string]any{"closes": "704"}, "fee in another currency"},
		{map[string]any{"closes": "705"}, "not found"},
		{map[string]any{"closes": "999"}, "not found"},
		{map[string]any{"closes": "70a"}, "OKX order ID"},
		{map[string]any{"plan": testPlan("94000")}, "either plan or closes"},
		{map[string]any{"side": "sell"}, "only to Spot buys"},
		{map[string]any{"instrument": "BTC-USDT-SWAP", "size": "1", "price": "99000"}, "only to Spot buys"},
		{map[string]any{"size": "0.011"}, "per-order limit"},
		{map[string]any{"order_type": "market", "price": nil}, "size_unit quote"},
	} {
		if _, msg := do("place_order", base(c.change)); !strings.Contains(msg, c.want) {
			t.Fatal(c.change, msg)
		}
	}
	if ex.writes() != 0 {
		t.Fatal(ex.calls)
	}
	// A market closing buy sized in USDT has a known cost.
	if r, msg := do("place_order", base(map[string]any{"order_type": "market", "price": nil, "size": "150", "size_unit": "quote"})); msg != "" || r.Closes != "700" {
		t.Fatal(msg)
	}
}

func TestClosesKeepsDrawdownAndBatchRules(t *testing.T) {
	ex := closesFake()
	cs := connect(t, ex, Options{Trading: true})
	buy := map[string]any{"closes": "700", "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.001", "price": "99000"}
	if _, msg := call[BatchResult](t, cs, "place_batch_orders", map[string]any{"orders": []any{buy}}); !strings.Contains(msg, "not accepted in a batch") {
		t.Fatal(msg)
	}
	if _, msg := call[OrderResult](t, cs, "place_order", buy); msg != "" {
		t.Fatal(msg)
	}
	ex.balance.TotalEq = "21000"
	if _, msg := call[OrderResult](t, cs, "place_order", buy); !strings.Contains(msg, "drawdown") {
		t.Fatal(msg)
	}
	trig := map[string]any{"closes": "700", "instrument": "BTC-USDT", "side": "buy", "trigger_price": "99500", "order_price": "99000", "size": "0.001"}
	if _, msg := call[OrderResult](t, cs, "place_trigger_order", trig); !strings.Contains(msg, "drawdown") {
		t.Fatal(msg)
	}
	ex.balance.TotalEq = "25000"
	// A stop-buy keeps its full value reserved: 99 + 99 fits, a third 99 does not.
	r, msg := call[OrderResult](t, cs, "place_trigger_order", trig)
	if msg != "" || r.Closes != "700" || len(ex.algoPlaced) != 1 {
		t.Fatal(msg, r)
	}
	if _, msg := call[OrderResult](t, cs, "place_trigger_order", trig); !strings.Contains(msg, "net proceeds") {
		t.Fatal(msg)
	}
	if len(ex.placed) != 1 || len(ex.algoPlaced) != 1 {
		t.Fatal(ex.placed, ex.algoPlaced)
	}
}

// A recorded buy that OKX does not know holds its value for two minutes, in
// case it is still in flight; a leftover lock refuses closing buys.
func TestClosesInFlightAndLock(t *testing.T) {
	dir, now := t.TempDir(), testNow
	ex, do := tradingSession(t, closesFake(), Options{RiskDir: dir, Now: func() time.Time { return now }})
	buy := map[string]any{"closes": "700", "instrument": "BTC-USDT", "side": "buy", "order_type": "limit", "size": "0.0015", "price": "99000"}
	ex.writeErr = errors.New("network down")
	if _, msg := do("place_order", buy); !strings.Contains(msg, "network down") {
		t.Fatal(msg)
	}
	ex.writeErr = nil
	if _, msg := do("place_order", buy); !strings.Contains(msg, "net proceeds") {
		t.Fatal(msg)
	}
	now = now.Add(closesInFlight)
	ex.balance.UTime = ms(now)
	if _, msg := do("place_order", buy); msg != "" {
		t.Fatal(msg)
	}
	lock := riskstate.Dir(filepath.Join(dir, "closes"), false, "1") + ".lock"
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if _, msg := do("place_order", buy); !strings.Contains(msg, "ledger busy") {
		t.Fatal(msg)
	}
}
