package mcpserver

import (
	"errors"
	"testing"

	"okx-mcp/internal/okx"
)

func leverageFixture() (*fakeExchange, map[string]any) {
	ex := newFake().tradeKey()
	ex.instruments[okx.InstSwap][0].Lever = "5"
	ex.leverage = []okx.Leverage{{InstID: "BTC-USDT-SWAP", Mode: "isolated", Side: "net", Value: "2"}}
	return ex, map[string]any{"instrument": "BTC-USDT-SWAP", "position_side": "net", "environment": "demo", "expected_leverage": "2", "leverage": 3, "confirmed": true}
}
func TestLeverageReadAndChange(t *testing.T) {
	for _, side := range []string{"net", "long", "short"} {
		ex, args := leverageFixture()
		args["position_side"] = side
		want := side
		if side == "net" {
			want = ""
		} else {
			ex.config.PosMode = "long_short_mode"
			ex.leverage[0].Side = side
		}
		cs := connect(t, ex, Options{Trading: true, Demo: true, MaxLeverage: 4})
		before, msg := call[LeverageInfo](t, cs, "get_leverage", map[string]any{"instrument": "BTC-USDT-SWAP", "position_side": side})
		if msg != "" || before.Current != "2" || before.Maximum != "5" || before.LocalLimit != 4 || before.Environment != "demo" || ex.writes() != 0 {
			t.Fatal(before, msg)
		}
		after, msg := call[LeverageInfo](t, cs, "set_leverage", args)
		if msg != "" || after.Current != "3" || !after.Changed || ex.writes() != 1 || ex.leverageChanges[0].Side != want || ex.callCount("Leverage") != 3 || ex.callCount("AccountConfig") != 2 {
			t.Fatal(after, msg, ex.calls)
		}
		if _, msg = call[LeverageInfo](t, cs, "set_leverage", args); msg == "" || ex.writes() != 1 {
			t.Fatal("stale request accepted")
		}
		args["expected_leverage"] = "3"
		after, msg = call[LeverageInfo](t, cs, "set_leverage", args)
		if msg != "" || after.Changed || ex.writes() != 1 {
			t.Fatal(after, msg)
		}
	}
}
func TestLeverageRefusals(t *testing.T) {
	for name, change := range map[string]func(*fakeExchange, map[string]any){
		"no confirmation":   func(e *fakeExchange, a map[string]any) { a["confirmed"] = false },
		"wrong environment": func(e *fakeExchange, a map[string]any) { a["environment"] = "live" },
		"wrong side":        func(e *fakeExchange, a map[string]any) { a["position_side"] = "short" },
		"wrong mode":        func(e *fakeExchange, a map[string]any) { e.config.AcctLv = okx.AcctSpot },
		"wrong instrument":  func(e *fakeExchange, a map[string]any) { a["instrument"] = "BTC-USDT" },
		"local limit":       func(e *fakeExchange, a map[string]any) { a["leverage"] = 7 },
		"exchange limit":    func(e *fakeExchange, a map[string]any) { a["leverage"] = 6 },
		"withdraw":          func(e *fakeExchange, a map[string]any) { e.config.Perm = "read_only,trade,withdraw" },
		"read only":         func(e *fakeExchange, a map[string]any) { e.config.Perm = "read_only" },
		"ambiguous":         func(e *fakeExchange, a map[string]any) { e.leverage = append(e.leverage, e.leverage[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			ex, args := leverageFixture()
			change(ex, args)
			cs := connect(t, ex, Options{Trading: true, Demo: true, MaxLeverage: 6})
			if _, msg := call[LeverageInfo](t, cs, "set_leverage", args); msg == "" || ex.writes() != 0 {
				t.Fatal(msg, ex.calls)
			}
		})
	}
}
func TestLeverageUncertainWrite(t *testing.T) {
	ex, args := leverageFixture()
	ex.writeErr = errors.New("timeout")
	cs := connect(t, ex, Options{Trading: true, Demo: true, MaxLeverage: 3})
	if _, msg := call[LeverageInfo](t, cs, "set_leverage", args); msg == "" || ex.writes() != 1 {
		t.Fatal(msg, ex.calls)
	}
}
