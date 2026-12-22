package mcpserver

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const profitabilityTool = "calculate_spot_profitability"

func TestProfitabilityReferenceOffline(t *testing.T) {
	for _, trading := range []bool{false, true} {
		ex := newFake()
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: errors.New("offline")})
		r, msg := call[ProfitabilityResult](t, cs, profitabilityTool, map[string]any{"buy_price": "99", "sell_price": "100"})
		if msg != "" {
			t.Fatal(msg)
		}
		if !slices.Equal(r.DefaultsUsed, []string{"size_usdt", "buy_fee_bps", "sell_fee_bps", "win_probability_pct", "gain_bps", "loss_bps", "other_costs_bps"}) {
			t.Errorf("defaults not disclosed: %+v", r)
		}
		if c := r.BuyThenSell; c.InitialUSDT != "500" || c.FinalUSDT != "504.04090909090909090909" ||
			c.NetUSDT != "4.04090909090909090909" || c.BreakEvenSellPrice != "99.19829739649559469379" {
			t.Errorf("USDT result: %+v", c)
		}
		if c := r.SellThenBuy; c.SoldBase != "5" || c.ProceedsUSDT != "499.5" || c.RepurchasedBase != "5.04040909090909090909" ||
			c.NetBase != "0.04040909090909090909" || c.BreakEvenBuyPrice != "99.8001" {
			t.Errorf("inventory result: %+v", c)
		}
		if m := r.BinaryModel; !m.Illustrative || m.TotalCostBps != "24" || m.BreakEvenProbabilityPct != "64" || !m.BreakEvenPossible || m.ExpectedNetBps != "-4" || m.ExpectedNetUSDT != "-0.2" {
			t.Errorf("binary model: %+v", m)
		}
		if len(ex.calls) != 0 || ex.writes() != 0 {
			t.Fatalf("exchange was called: %v", ex.calls)
		}
	}
}

func TestProfitabilityAsymmetricFees(t *testing.T) {
	args := map[string]any{
		"size_usdt": "1000", "buy_price": "100", "sell_price": "125", "buy_fee_bps": "8", "sell_fee_bps": "10",
		"gain_bps": "60", "loss_bps": "40", "win_probability_pct": "70", "other_costs_bps": "4",
	}
	cs := connect(t, newFake(), Options{})
	r, msg := call[ProfitabilityResult](t, cs, profitabilityTool, args)
	if msg != "" || len(r.DefaultsUsed) != 0 {
		t.Fatalf("unexpected defaults or error: %v %s", r.DefaultsUsed, msg)
	}
	if c := r.BuyThenSell; c.BuyFeeBase != "0.008" || c.AcquiredBase != "9.992" || c.SellFeeUSDT != "1.249" || c.NetUSDT != "247.751" {
		t.Errorf("wrong received asset fee: %+v", c)
	}
	if c := r.SellThenBuy; c.SoldBase != "8" || c.SellFeeUSDT != "1" || c.BuyFeeBase != "0.007992" ||
		c.NetBase != "1.982008" || c.BreakEvenBuyPrice != "124.7751" {
		t.Errorf("wrong repurchase: %+v", c)
	}
	if m := r.BinaryModel; m.Illustrative || m.ExpectedNetBps != "8" || m.ExpectedNetUSDT != "0.8" || m.TotalCostBps != "22" || m.BreakEvenProbabilityPct != "62" {
		t.Errorf("wrong expectation: %+v", m)
	}
	// Other execution costs affect the binary model only. The leg prices
	// already include the book's slippage.
	args["other_costs_bps"] = "14"
	stress, msg := call[ProfitabilityResult](t, cs, profitabilityTool, args)
	if msg != "" || r.BuyThenSell != stress.BuyThenSell || r.SellThenBuy != stress.SellThenBuy || stress.BinaryModel.ExpectedNetBps != "-2" {
		t.Fatalf("double counted slippage: %+v %s", stress, msg)
	}
}

func TestProfitabilityBreakEvenAndLoss(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	for _, tc := range []struct{ buy, sell, cash, units string }{
		{"100", "99", "-5.989505", "-0.06050005050505050505"},
		{"101", "100", "-5.94009900990099009901", "-0.05940099009900990099"},
		{"99.8001", "100", "0", "0"},
		{"100", "100", "-0.9995", "-0.009995"},
	} {
		r, msg := call[ProfitabilityResult](t, cs, profitabilityTool, map[string]any{"buy_price": tc.buy, "sell_price": tc.sell, "win_probability_pct": "64"})
		if msg != "" || r.BuyThenSell.NetUSDT != tc.cash || r.SellThenBuy.NetBase != tc.units || r.BinaryModel.ExpectedNetBps != "0" {
			t.Errorf("buy %s sell %s: %+v %s", tc.buy, tc.sell, r, msg)
		}
	}
}

func TestProfitabilityProbabilityBoundaries(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	for _, tc := range []struct {
		probability, cost, threshold, ev string
		possible                         bool
	}{
		{"0", "0", "40", "-40", true},
		{"100", "0", "40", "60", true},
		{"100", "60", "100", "0", true},
		{"100", "61", "101", "-1", false},
	} {
		r, msg := call[ProfitabilityResult](t, cs, profitabilityTool, map[string]any{
			"buy_price": "2", "sell_price": "2", "buy_fee_bps": "0", "sell_fee_bps": "0",
			"other_costs_bps": tc.cost, "win_probability_pct": tc.probability,
		})
		m := r.BinaryModel
		if msg != "" || m.ExpectedNetBps != tc.ev || m.BreakEvenPossible != tc.possible || m.BreakEvenProbabilityPct != tc.threshold ||
			r.BuyThenSell.NetUSDT != "0" || r.SellThenBuy.NetBase != "0" {
			t.Errorf("boundary %+v: %+v %s", tc, r, msg)
		}
	}
}

func TestProfitabilityPreservesSmallLoss(t *testing.T) {
	_, r, err := calculateSpotProfitability(t.Context(), nil, ProfitabilityInput{
		SizeUSDT: "0.00000000000000000001", BuyPrice: "100", SellPrice: "100",
	})
	if err != nil || r.BuyThenSell.NetUSDT != "-0.00000000000000000000001999" || r.BinaryModel.ExpectedNetUSDT != "-0.000000000000000000000004" {
		t.Errorf("loss rounded away: %+v %v", r, err)
	}
}

func TestProfitabilityInvalidInputs(t *testing.T) {
	cs := connect(t, newFake(), Options{})
	for _, tc := range []struct{ field, value string }{
		{"buy_price", "0"}, {"sell_price", ""}, {"sell_price", "-1"}, {"buy_price", "1/2"}, {"size_usdt", "1e10"},
		{"size_usdt", "0"}, {"buy_fee_bps", "10000"}, {"sell_fee_bps", "10000.0001"}, {"sell_fee_bps", "-1"},
		{"win_probability_pct", "100.00001"}, {"win_probability_pct", "-1"}, {"gain_bps", "0"}, {"loss_bps", "NaN"},
		{"loss_bps", "0"}, {"other_costs_bps", "-2"}, {"buy_price", strings.Repeat("9", 21)},
	} {
		args := map[string]any{"buy_price": "99", "sell_price": "100"}
		args[tc.field] = tc.value
		if _, msg := call[ProfitabilityResult](t, cs, profitabilityTool, args); !strings.Contains(msg, tc.field) {
			t.Errorf("expected rejection of %s=%q, got %q", tc.field, tc.value, msg)
		}
	}
}

// Supplying only the probability still leaves default gain and loss (S03).
func TestProfitabilityIllustrativeModel(t *testing.T) {
	for _, tc := range []struct {
		in   ProfitabilityInput
		want bool
	}{
		{ProfitabilityInput{BuyPrice: "100", SellPrice: "101", WinProbabilityPct: "55"}, true},
		{ProfitabilityInput{BuyPrice: "100", SellPrice: "101", WinProbabilityPct: "55", GainBps: "80", LossBps: "50"}, false},
	} {
		r, err := SpotProfitability(tc.in)
		if err != nil || r.BinaryModel.Illustrative != tc.want {
			t.Fatal(tc.in, r.BinaryModel, err)
		}
	}
}
