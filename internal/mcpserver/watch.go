package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// LiquidityEvent describes a transition, not every periodic observation.
type LiquidityEvent struct {
	At     time.Time       `json:"at"`
	Kind   string          `json:"kind"`
	Result LiquidityResult `json:"result"`
}

type liquidityState struct {
	status   string // Last known decision, even during an outage.
	missing  bool
	observed time.Time
}

func (state *liquidityState) update(row LiquidityResult) string {
	if row.Status != "unavailable" && row.ObservedAt != nil {
		if row.ObservedAt.Before(state.observed) {
			return ""
		}
		state.observed = *row.ObservedAt
	}
	if row.Status == "unavailable" {
		if state.missing {
			return ""
		}
		state.missing = true
		return "unavailable"
	}
	previous, missing := state.status, state.missing
	state.status, state.missing = row.Status, false
	switch {
	case previous == "":
		return "initial"
	case previous != row.Status:
		if row.Status == "passed" {
			return "entered"
		}
		return "exited"
	case missing:
		return "recovered"
	}
	return ""
}

// WatchLiquidity polls sequentially. Count is the number of attempts, including
// transient failures. A failed poll never acts like a threshold crossing.
func WatchLiquidity(ctx context.Context, ex Exchange, in LiquidityInput, interval time.Duration, count int, emit func(LiquidityEvent) error) error {
	if interval < 5*time.Second || count < 0 {
		return fmt.Errorf("interval must be at least 5s and count must be non-negative")
	}
	template, limits, err := liquidityRequest(in)
	if err != nil {
		return err
	}
	s := service{ex: ex, opts: Options{Now: time.Now}}
	states := make([]liquidityState, len(template.Results))
	for i := 0; count == 0 || i < count; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(interval):
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		scan := template
		scan.Results = slices.Clone(template.Results)
		err = s.fillLiquidity(ctx, &scan, limits)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			scan.GeneratedAt = time.Now().UTC()
			for j := range scan.Results {
				scan.Results[j].Status = "unavailable"
				scan.Results[j].Reasons = []string{"public_request_failed"}
			}
		}
		for j, row := range scan.Results {
			kind := states[j].update(row)
			if kind != "" {
				if err := emit(LiquidityEvent{At: scan.GeneratedAt, Kind: kind, Result: row}); err != nil {
					return err
				}
			}
		}
		if err != nil && i+1 == count {
			return err
		}
	}
	return nil
}
