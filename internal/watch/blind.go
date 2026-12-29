package watch

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/datastore"
)

// A watch that sees nothing must say so (PL-17). When a pass runs without
// market data, it records an event itself. When no pass runs at all, nothing
// can record one: Health tells whoever reads the watch.
const (
	// BlindAfter is how long a pair stays without market data before the
	// watch raises an event, over at least two passes.
	BlindAfter = 10 * time.Minute
	// lateAfter is the least time without a pass that Health reports.
	lateAfter = 15 * time.Minute

	kindBlind    = "watch-blind"
	kindRestored = "watch-restored"

	// System is the entry and the detector of the watch's own events. No
	// entry can take it as its ID.
	System = "*watch"

	blindKey  = "blind"
	passesKey = "passes"
)

// outage is one pair without market data.
type outage struct {
	// SinceMS is when the pair's market was last seen, or its first failure.
	SinceMS int64 `json:"since_ms"`
	// Told says that an event reported it.
	Told bool `json:"told"`
}

type blindState struct {
	Pairs map[string]outage `json:"pairs"`
	// Seen is when each pair's market was last seen. A pass can succeed on
	// stored candles while OKX is silent: what it saw then ends with the
	// last closed candle.
	Seen   map[string]int64 `json:"seen"`
	Reason string           `json:"reason,omitempty"`
}

func loadBlind(ctx context.Context, store *datastore.Store) (blindState, error) {
	b := blindState{}
	raw, _, err := store.WatchState(ctx, blindKey)
	if err != nil {
		return b, err
	}
	_ = json.Unmarshal([]byte(raw), &b)
	if b.Pairs == nil {
		b.Pairs = map[string]outage{}
	}
	return b, nil
}

func names(pairs []string) string {
	slices.Sort(pairs)
	if len(pairs) > 5 {
		return strings.Join(pairs[:5], ", ") + fmt.Sprintf(" and %d more", len(pairs)-5)
	}
	return strings.Join(pairs, ", ")
}

func lasted(d time.Duration) string {
	if d < 2*time.Hour {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%.1f h", d.Hours())
}

// track updates the outages with one pass: failed holds the reason of each
// pair without market data, and priced the pairs with a price of this pass.
// It returns the events to record and the state to keep.
func (b blindState) track(insts []string, failed map[string]string, priced map[string]float64, reason string, now time.Time) ([]Alert, blindState) {
	next := blindState{Pairs: map[string]outage{}, Seen: map[string]int64{}}
	var dark, back []string
	oldest, longest := now.UnixMilli(), int64(0)
	for _, inst := range insts {
		was, known := b.Pairs[inst]
		if _, bad := failed[inst]; !bad {
			next.Seen[inst] = now.UnixMilli()
			if priced[inst] <= 0 {
				next.Seen[inst] = max(b.Seen[inst], bars.LastClose(now, "5m").UnixMilli())
			}
			if known && was.Told {
				back = append(back, inst)
				longest = max(longest, now.UnixMilli()-was.SinceMS)
			}
			continue
		}
		if !known {
			was = outage{SinceMS: b.Seen[inst]}
			if was.SinceMS == 0 {
				was.SinceMS = now.UnixMilli()
			}
		} else if !was.Told && now.UnixMilli()-was.SinceMS >= BlindAfter.Milliseconds() {
			was.Told = true
			dark = append(dark, inst)
			oldest = min(oldest, was.SinceMS)
			if reason == "" {
				reason = failed[inst]
			}
		}
		next.Pairs[inst] = was
	}
	next.Reason = b.Reason
	reason, _, _ = strings.Cut(reason, ", other requests of this pass")
	var out []Alert
	event := func(kind, severity, msg string, pairs []string, ms int64) {
		out = append(out, Alert{Entry: System, Instrument: AllOrders, Detector: System, Kind: kind, Severity: severity, Message: msg,
			Data: data(map[string]any{"pairs": pairs, "count": len(pairs), "watched": len(insts), "minutes": ms / 60000, "reason": reason}), Key: fmt.Sprintf("%s:%d", kind, now.UnixMilli())})
	}
	if len(dark) > 0 {
		next.Reason = clip(reason, 200)
		ms := now.UnixMilli() - oldest
		event(kindBlind, Action, fmt.Sprintf("no market data for %s on %d of %d watched pairs (%s): crossings, touched orders and stops are not seen there. %s",
			lasted(time.Duration(ms)*time.Millisecond), len(dark), len(insts), names(dark), next.Reason), dark, ms)
	}
	if len(back) > 0 {
		reason = ""
		read := "the 5-minute candles of the gap were read"
		if longest > int64(history)*5*60*1000 {
			read = "only the last 8 hours of the gap were read: check your orders on OKX"
		}
		event(kindRestored, Info, fmt.Sprintf("market data is back after %s on %d of %d watched pairs (%s): %s",
			lasted(time.Duration(longest)*time.Millisecond), len(back), len(insts), names(back), read), back, longest)
	}
	return out, next
}

// Health is what a reader must know before trusting the absence of events.
type Health struct {
	Blind bool `json:"blind"`
	// Since is the last time the watch saw the market.
	Since   time.Time `json:"since"`
	Warning string    `json:"warning,omitempty"`
}

// Check reports a watch that no longer sees the market: no pass for longer
// than usual, or passes without data. A watch without active entries is
// fine.
func Check(ctx context.Context, store *datastore.Store, now time.Time) (Health, error) {
	var h Health
	list, err := Load(ctx, store)
	if err != nil {
		return h, err
	}
	var last, added int64
	active := 0
	for _, e := range list {
		if e.Paused || e.Expired(now) || len(e.Specs) == 0 {
			continue
		}
		active++
		last = max(last, e.LastPassMS)
		if added == 0 || e.AddedMS < added {
			added = e.AddedMS
		}
	}
	if active == 0 {
		return h, nil
	}
	const run = "check okx-mcp daemon status, then restart daemon run or watch serve"
	if last == 0 {
		if h.Since = time.UnixMilli(added).UTC(); now.Sub(h.Since) >= lateAfter {
			h.Blind, h.Warning = true, "the watch is blind: no pass has run since the entries were added; "+run
		}
		return h, nil
	}
	h.Since = time.UnixMilli(last).UTC()
	// Passes every hour, or by hand, are late only against their own pace.
	late := lateAfter
	var pace [2]int64
	if raw, ok, err := store.WatchState(ctx, passesKey); err != nil {
		return h, err
	} else if ok && json.Unmarshal([]byte(raw), &pace) == nil && pace[1] > pace[0] && pace[0] > 0 {
		late = max(late, time.Duration(pace[1]-pace[0])*time.Millisecond*5/2)
	}
	if gone := now.Sub(h.Since); gone >= late {
		h.Blind, h.Warning = true, fmt.Sprintf("the watch is blind: no pass for %s, so nothing has been seen since %s; %s", lasted(gone), h.Since.Format("2006-01-02 15:04 UTC"), run)
		return h, nil
	}
	b, err := loadBlind(ctx, store)
	if err != nil {
		return h, err
	}
	var dark []string
	oldest := now.UnixMilli()
	for inst, o := range b.Pairs {
		if o.Told {
			dark = append(dark, inst)
			oldest = min(oldest, o.SinceMS)
		}
	}
	if len(dark) > 0 {
		h.Since = time.UnixMilli(oldest).UTC()
		sight := "blind"
		if len(dark) < len(b.Pairs)+len(b.Seen) {
			sight = "partly blind"
		}
		h.Blind, h.Warning = true, fmt.Sprintf("the watch is %s: no market data since %s for %s. %s", sight, h.Since.Format("2006-01-02 15:04 UTC"), names(dark), b.Reason)
	}
	return h, nil
}
