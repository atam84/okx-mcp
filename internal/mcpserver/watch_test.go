package mcpserver

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"okx-mcp/internal/okx"
)

type watchExchange struct {
	*fakeExchange
	values []string
}

func (e *watchExchange) Tickers(_ context.Context, _ string) ([]okx.Ticker, error) {
	v := e.values[0]
	e.values = e.values[1:]
	if v == "offline" {
		return nil, errors.New("offline")
	}
	ticker := boundaryTicker()
	ticker.Ts = ms(time.Now())
	ticker.VolCcy24h = okx.Text(v)
	return []okx.Ticker{ticker}, nil
}

func TestWatchLiquidityChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		values := []string{"0", "0", "50", "60", "offline", "offline", "70", "offline", "20", "30", "55"}
		ex := &watchExchange{newFake(), values}
		in := LiquidityInput{Pairs: []string{"BTC-USDT"}, MinVolume24hUSDT: "50"}
		var got []string
		start := time.Now()
		err := WatchLiquidity(t.Context(), ex, in, 5*time.Second, len(values), func(e LiquidityEvent) error {
			got = append(got, e.Kind+"/"+e.Result.Status)
			return nil
		})
		want := []string{"initial/rejected", "entered/passed", "unavailable/unavailable", "recovered/passed", "unavailable/unavailable", "exited/rejected", "entered/passed"}
		if err != nil || !slices.Equal(want, got) || len(ex.values) > 0 || time.Since(start) != 50*time.Second {
			t.Fatal(err, got)
		}
	})
}

func TestWatchLiquidityStop(t *testing.T) {
	ex := &watchExchange{newFake(), []string{"0", "offline", "1"}}
	in := LiquidityInput{Pairs: []string{"BTC-USDT"}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	emit := func(e LiquidityEvent) error { cancel(); return nil }
	if err := WatchLiquidity(ctx, ex, in, time.Second, 0, emit); err == nil || len(ex.calls) != 0 {
		t.Fatal(err)
	}
	if err := WatchLiquidity(ctx, ex, in, time.Minute, 0, emit); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := WatchLiquidity(t.Context(), ex, in, time.Minute, 1, emit); err == nil {
		t.Fatal("last scan failure ignored")
	}
	closed := errors.New("writer closed")
	if err := WatchLiquidity(t.Context(), ex, in, time.Minute, 0, func(LiquidityEvent) error { return closed }); !errors.Is(err, closed) {
		t.Fatal(err)
	}
}
