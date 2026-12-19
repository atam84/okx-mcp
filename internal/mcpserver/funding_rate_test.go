package mcpserver

import (
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func fundingFixture() *fakeExchange {
	ex := newFake()
	ex.forecast = okx.FundingRate{Ts: ms(testNow), Rate: "-0.0000761291199822", FundingTime: ms(testNow.Add(time.Hour)), NextFundingTime: ms(testNow.Add(5 * time.Hour))}
	ex.settlements = []okx.FundingRate{
		{FundingTime: ms(testNow.Add(-3 * time.Hour)), Rate: "0.00010", RealizedRate: "0.00011"},
		{FundingTime: ms(testNow.Add(-11 * time.Hour)), Rate: "0"},
	}
	return ex
}

func TestFundingRatePublic(t *testing.T) {
	for _, trading := range []bool{false, true} {
		ex := fundingFixture()
		cs := connect(t, ex, Options{Trading: trading, CredentialsErr: okx.ErrNoCredentials})
		r, msg := call[FundingReport](t, cs, "get_funding_rate", map[string]any{"instrument": " btc-usdt-swap "})
		if msg != "" || r.Forecast != "-0.0000761291199822" || !r.FundingAt.Equal(testNow.Add(time.Hour)) || r.FollowingAt == nil || r.FollowingAt.Sub(r.FundingAt) != 4*time.Hour || len(r.History) != 2 || r.History[0].Realized != "" || r.History[0].Forecast != "0" || r.History[1].Realized != "0.00011" || r.History[1].Forecast != "0.00010" {
			t.Fatal(r, msg)
		}
		if ex.callCount("FundingRateHistory BTC-USDT-SWAP 12") != 1 || ex.callCount("FundingRate BTC-USDT-SWAP") != 1 || len(ex.calls) != 2 {
			t.Fatal(ex.calls)
		}
	}
}

func TestFundingRateForecastOnly(t *testing.T) {
	ex := fundingFixture()
	ex.forecast.NextFundingTime = ""
	ex.forecast.Rate = "0"
	cs := connect(t, ex, Options{})
	r, msg := call[FundingReport](t, cs, "get_funding_rate", map[string]any{"instrument": "BTC-USDT-SWAP", "limit": 0})
	if msg != "" || r.FollowingAt != nil || r.Forecast != "0" || r.History == nil || len(r.History) != 0 || len(ex.calls) != 1 {
		t.Fatal(r, msg, ex.calls)
	}
}

func TestFundingRateValidation(t *testing.T) {
	ex := newFake()
	cs := connect(t, ex, Options{})
	for _, args := range []map[string]any{
		{"instrument": "ANY"}, {"instrument": "BTC-USDT"}, {"instrument": "BTC-USD-270326"},
		{"instrument": "BTC-USD-SWAP", "limit": 401}, {"instrument": "BTC-USD-SWAP", "limit": -1},
	} {
		if _, msg := call[FundingReport](t, cs, "get_funding_rate", args); msg == "" || len(ex.calls) != 0 {
			t.Fatal(args, msg, ex.calls)
		}
	}
}

func TestFundingRateBadSnapshots(t *testing.T) {
	for name, change := range map[string]func(*fakeExchange){
		"expired": func(ex *fakeExchange) {
			ex.forecast.Ts = ms(testNow.Add(-time.Minute))
			ex.forecast.FundingTime = ms(testNow)
		},
		"reversed":     func(ex *fakeExchange) { ex.forecast.NextFundingTime = ex.forecast.FundingTime },
		"duplicate":    func(ex *fakeExchange) { ex.settlements[1] = ex.settlements[0] },
		"future":       func(ex *fakeExchange) { ex.settlements[0].FundingTime = ms(testNow.Add(time.Second)) },
		"missing":      func(ex *fakeExchange) { ex.forecast.Rate = "" },
		"invalid":      func(ex *fakeExchange) { ex.settlements[0].RealizedRate = "-1/4" },
		"both missing": func(ex *fakeExchange) { ex.settlements[1].Rate = "" },
	} {
		t.Run(name, func(t *testing.T) {
			ex := fundingFixture()
			change(ex)
			cs := connect(t, ex, Options{})
			if _, msg := call[FundingReport](t, cs, "get_funding_rate", map[string]any{"instrument": "BTC-USDT-SWAP"}); msg == "" {
				t.Fatal("invalid data accepted")
			}
		})
	}
}
