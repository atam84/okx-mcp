package history

import (
	"cmp"
	"context"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"okx-mcp/internal/localdata"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

type Sample struct {
	At    int64  `json:"at_ms"`
	Value string `json:"equity_usd"`
}
type Flow struct {
	ID     string `json:"id"`
	At     int64  `json:"at_ms"`
	Kind   string `json:"kind"`
	Amount string `json:"amount_usd"`
}
type EquityInput struct {
	Samples []Sample `json:"samples,omitempty"`
	Flows   []Flow   `json:"flows,omitempty"`
}
type Timeline struct {
	Version int    `json:"timeline_version"`
	Account string `json:"account_hash"`
	EquityInput
}
type Point struct {
	Sample
	NetFlows string `json:"net_flows_usd"`
	Adjusted string `json:"adjusted_usd"`
	PnL      string `json:"pnl_usd"`
}

var money = regexp.MustCompile(`^-?[0-9]{1,20}(\.[0-9]{1,20})?$`)

func validTime(ms int64) bool { return ms > 0 && ms <= 253402300799999 }

func (t Timeline) Points() ([]Point, error) {
	if t.Version != 1 || t.Account == "" || len(t.Samples) == 0 {
		return nil, fmt.Errorf("invalid or empty equity timeline")
	}
	start := t.Samples[0].At
	last := t.Samples[len(t.Samples)-1].At
	ids := map[string]bool{}
	prev := start
	for _, f := range t.Flows {
		if f.At <= start || f.At < prev || f.At > last || strings.TrimSpace(f.ID) == "" || ids[f.ID] || f.Kind != "deposit" && f.Kind != "withdraw" || !money.MatchString(f.Amount) {
			return nil, fmt.Errorf("invalid flow or outside (first,last]")
		}
		x, _ := new(big.Rat).SetString(f.Amount)
		if x.Sign() <= 0 {
			return nil, fmt.Errorf("flow amount must be positive")
		}
		ids[f.ID] = true
		prev = f.At
	}
	var initial, net big.Rat
	var points []Point
	j := 0
	for i, s := range t.Samples {
		if !validTime(s.At) || i > 0 && s.At <= t.Samples[i-1].At || !money.MatchString(s.Value) {
			return nil, fmt.Errorf("invalid or unordered equity sample")
		}
		value, _ := new(big.Rat).SetString(s.Value)
		if i == 0 {
			initial.Set(value)
		}
		for j < len(t.Flows) && t.Flows[j].At <= s.At {
			f := t.Flows[j]
			x, _ := new(big.Rat).SetString(f.Amount)
			if f.Kind == "withdraw" {
				x.Neg(x)
			}
			net.Add(&net, x)
			j++
		}
		value.Sub(value, &net)
		points = append(points, Point{s, portfolio.FormatDecimal(&net, 20), portfolio.FormatDecimal(value, 20), portfolio.FormatDecimal(value.Sub(value, &initial), 20)})
	}
	return points, nil
}

func LoadTimeline(path string) (Timeline, error) {
	var t Timeline
	if err := localdata.Read(path, &t); err != nil {
		return Timeline{}, err
	}
	_, err := t.Points()
	return t, err
}

func Merge(path, account string, in EquityInput) (Timeline, error) {
	return localdata.Update(path, func(t *Timeline, fresh bool) error {
		if fresh {
			if account == "" {
				account = "offline"
			}
			*t = Timeline{Version: 1, Account: account}
		} else {
			if _, err := t.Points(); err != nil {
				return err
			}
			if account != "" && account != t.Account || account == "" && len(in.Samples) > 0 && t.Account != "offline" {
				return fmt.Errorf("equity account mismatch")
			}
		}
		samples := map[int64]Sample{}
		flows := map[string]Flow{}
		for _, s := range append(t.Samples, in.Samples...) {
			if old, ok := samples[s.At]; ok && old != s {
				return fmt.Errorf("conflicting equity sample")
			}
			samples[s.At] = s
		}
		for _, f := range append(t.Flows, in.Flows...) {
			if old, ok := flows[f.ID]; ok && old != f {
				return fmt.Errorf("conflicting flow ID")
			}
			flows[f.ID] = f
		}
		t.Samples = nil
		t.Flows = nil
		for _, s := range samples {
			t.Samples = append(t.Samples, s)
		}
		for _, f := range flows {
			t.Flows = append(t.Flows, f)
		}
		slices.SortFunc(t.Samples, func(a, b Sample) int { return cmp.Compare(a.At, b.At) })
		slices.SortFunc(t.Flows, func(a, b Flow) int {
			if a.At == b.At {
				return strings.Compare(a.ID, b.ID)
			}
			return cmp.Compare(a.At, b.At)
		})
		_, err := t.Points()
		return err
	})
}

type BalanceSource interface {
	Source
	Balance(context.Context) (okx.AccountBalance, error)
}

func Record(ctx context.Context, c BalanceSource, path string, now time.Time) (Timeline, error) {
	account, err := Account(ctx, c)
	if err != nil {
		return Timeline{}, err
	}
	b, err := c.Balance(ctx)
	if err != nil {
		return Timeline{}, err
	}
	at, err := strconv.ParseInt(string(b.UTime), 10, 64)
	if err != nil || at < now.UnixMilli()-60000 || at > now.UnixMilli()+5000 {
		return Timeline{}, fmt.Errorf("stale account balance")
	}
	return Merge(path, account, EquityInput{Samples: []Sample{{at, string(b.TotalEq)}}})
}
