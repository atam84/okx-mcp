package news

import (
	"context"
	"okx-mcp/internal/okx"
	"path/filepath"
	"testing"
)

type marketFixture struct{}

func (marketFixture) HistoryCandles(_ context.Context, pair, _ string, _ int64, _ int) ([]okx.Candle, error) {
	price := "1"
	if pair == "BTC-USDT" {
		price = "100"
	}
	return []okx.Candle{{OpenMS: 60000, Confirmed: true, Close: price, Volume: "9"}, {OpenMS: 120000, Close: "2"}}, nil
}
func TestConfirmed(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "prices.db"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	for _, want := range []int{2, 0} {
		n, e := s.savePrices(t.Context(), marketFixture{}, "ADA-USDT", 200000)
		if e != nil || n != want {
			t.Fatal(n, e)
		}
	}
	p, e := s.Prices(t.Context(), "ADA-USDT", 1, 200000)
	if e != nil || len(p) != 1 || p[0].MS != 120000 || p[0].Price != 1 || p[0].Benchmark != 100 {
		t.Fatal(p, e)
	}
}
