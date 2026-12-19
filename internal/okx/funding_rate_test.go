package okx

import "testing"

func TestFundingRatePublic(t *testing.T) {
	const id = "BTC-USDT-SWAP"
	const uri = "/api/v5/public/funding-rate?instId=" + id
	const history = "/api/v5/public/funding-rate-history?instId=" + id + "&limit=3"
	const data = `[{"instId":"BTC-USDT-SWAP","instType":"SWAP","fundingRate":"-0.0000761291199822","fundingTime":"1797696000000","nextFundingTime":"1797724800000","ts":"1797672011902"}]`
	r, err := publicClient(t, uri, data).FundingRate(t.Context(), id)
	if err != nil || r.Rate != "-0.0000761291199822" || r.Ts != "1797672011902" || r.FundingTime != "1797696000000" || r.NextFundingTime != "1797724800000" {
		t.Fatal(r, err)
	}
	rows, err := publicClient(t, history, `[{"instId":"BTC-USDT-SWAP","instType":"SWAP","fundingTime":"1797667200000","fundingRate":"0.00012","realizedRate":"0.00011"}]`).FundingRateHistory(t.Context(), id, 3)
	if err != nil || len(rows) != 1 || rows[0].Rate != "0.00012" || rows[0].RealizedRate != "0.00011" || rows[0].FundingTime != "1797667200000" {
		t.Fatal(rows, err)
	}
	for _, wrong := range []string{`[{"instId":"BTC-USD-SWAP","instType":"SWAP"}]`, `[{"instId":"BTC-USDT-SWAP","instType":"SPOT"}]`} {
		if _, err := publicClient(t, uri, wrong).FundingRate(t.Context(), id); err == nil {
			t.Fatal("wrong forecast instrument")
		}
		if _, err := publicClient(t, history, wrong).FundingRateHistory(t.Context(), id, 3); err == nil {
			t.Fatal("wrong historical instrument")
		}
	}
}
