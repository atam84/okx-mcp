package bars

import (
	"context"
	"errors"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

func TestGrids(t *testing.T) {
	at := time.Date(2026, 10, 31, 15, 59, 0, 0, time.UTC)
	for frame, want := range map[string]string{"1m": "15:59", "5m": "15:55", "1h": "15:00", "4h": "12:00", "1d": "00:00", "1d_okx": "16:00"} {
		end := LastClose(at, frame)
		if end.Format("15:04") != want || end.After(at) || !OnGrid(end.UnixMilli(), frame) {
			t.Errorf("%s: %v", frame, end)
		}
	}
	if OnGrid(time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC).UnixMilli(), "1d_okx") || OnGrid(0, "1m") || OnGrid(60000, "1w") {
		t.Fatal("off-grid accepted")
	}
	if len(Order) != len(Steps) || len(OKX) != len(Steps) {
		t.Fatal("timeframe tables differ")
	}
}

type pages func(after int64, limit int) ([]okx.Candle, error)

func (p pages) HistoryCandles(_ context.Context, _, _ string, after int64, limit int) ([]okx.Candle, error) {
	return p(after, limit)
}

func bar(ms int64) okx.Candle {
	return okx.Candle{OpenMS: ms, Open: "1", High: "2", Low: "0.5", Close: "1.5", Volume: "3", QuoteVolume: "4.5", Confirmed: true}
}

func TestFillOnlyRequestsMissingEdges(t *testing.T) {
	const step = int64(60000)
	first, end := 100*step, 110*step
	have := map[int64]okx.Candle{}
	for ms := first; ms < end; ms += step {
		if ms != 108*step {
			have[ms] = bar(ms)
		}
	}
	calls := 0
	got, err := Fill(context.Background(), pages(func(after int64, limit int) ([]okx.Candle, error) {
		calls++
		if after != 109*step || limit != 1 {
			return nil, errors.New("requested more than the missing tail")
		}
		return []okx.Candle{bar(108 * step)}, nil
	}), "BTC-USDT", "1m", first, end, have, 10, nil)
	if err != nil || calls != 1 || len(got) != 1 || len(have) != 9 {
		t.Fatal(got, err, calls)
	}
	have[108*step] = bar(108 * step)
	if got, err = Fill(context.Background(), pages(func(int64, int) ([]okx.Candle, error) {
		return nil, errors.New("complete window must not be requested")
	}), "BTC-USDT", "1m", first, end, have, 10, nil); err != nil || got != nil {
		t.Fatal(got, err)
	}
	// Bars outside the missing range are ignored; two versions of a missing
	// one in the same answer are a conflict.
	other := bar(109 * step)
	other.Close = "1.2"
	outside := bar(105 * step)
	outside.Close = "1.2"
	delete(have, 109*step)
	_, err = Fill(context.Background(), pages(func(after int64, _ int) ([]okx.Candle, error) {
		return []okx.Candle{bar(109 * step), outside, other}, nil
	}), "BTC-USDT", "1m", 100*step, end, have, 10, nil)
	var conflict *ConflictError
	if !errors.As(err, &conflict) || conflict.Stored.Close != "1.5" || conflict.Received.Close != "1.2" {
		t.Fatal(err)
	}
}
