// Package orderbook reconstructs the public OKX Spot books channel.
// A book belongs to one connection and is discarded on any validation error.
package orderbook

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const MaxDepth = 400

type Level struct {
	Price    string `json:"price"`
	Quantity string `json:"quantity" jsonschema:"base asset quantity at this price"`
}

type View struct {
	Instrument string    `json:"instrument"`
	Demo       bool      `json:"demo"`
	ObservedAt time.Time `json:"observed_at" jsonschema:"OKX book timestamp in UTC"`
	ReceivedAt time.Time `json:"received_at" jsonschema:"original local reception time in UTC"`
	Sequence   int64     `json:"sequence"`
	Updates    int       `json:"updates" jsonschema:"incremental messages since the most recent snapshot"`
	Resyncs    int       `json:"resyncs" jsonschema:"number of replacement snapshots in this capture"`
	Bids       []Level   `json:"bids" jsonschema:"best bid first"`
	Asks       []Level   `json:"asks" jsonschema:"best ask first"`
}

type subscription struct {
	Channel    string `json:"channel"`
	Instrument string `json:"instId"`
}

type message struct {
	Event  string       `json:"event"`
	Code   string       `json:"code"`
	Arg    subscription `json:"arg"`
	Action string       `json:"action"`
	Data   []struct {
		Bids [][]string `json:"bids"`
		Asks [][]string `json:"asks"`
		TS   string     `json:"ts"`
		Prev *int64     `json:"prevSeqId"`
		Seq  *int64     `json:"seqId"`
	} `json:"data"`
}

var (
	pairPattern   = regexp.MustCompile(`^[A-Z0-9]{1,30}-USDT$`)
	numberPattern = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)
)

func NormalizePair(s string) (string, error) {
	id := strings.ToUpper(strings.TrimSpace(s))
	if !pairPattern.MatchString(id) || id == "USDT-USDT" {
		return "", errors.New("expected a Spot USDT instrument such as BTC-USDT")
	}
	return id, nil
}

// Keying by the exact rational value also handles different spellings
// of the same price in the initial snapshot and later updates.
type entry struct {
	Level
	price *big.Rat
}

type side map[string]entry

func (s side) update(changes [][]string, bids bool, depth int) ([]Level, error) {
	if changes == nil || len(changes) > 2*MaxDepth {
		return nil, errors.New("invalid book side")
	}
	for _, row := range changes {
		if len(row) != 4 || !numberPattern.MatchString(row[0]) || !numberPattern.MatchString(row[1]) {
			return nil, errors.New("invalid book level")
		}
		price, _ := new(big.Rat).SetString(row[0])
		qty, _ := new(big.Rat).SetString(row[1])
		if price.Sign() <= 0 {
			return nil, errors.New("non-positive book price")
		}
		key := price.RatString()
		if qty.Sign() == 0 {
			delete(s, key)
		} else {
			s[key] = entry{Level{Price: row[0], Quantity: row[1]}, price}
		}
	}
	if len(s) == 0 {
		return nil, errors.New("empty book side")
	}
	levels := make([]entry, 0, len(s))
	for _, v := range s {
		levels = append(levels, v)
	}
	slices.SortFunc(levels, func(a, b entry) int {
		if bids {
			return b.price.Cmp(a.price)
		}
		return a.price.Cmp(b.price)
	})
	// Retain all subscribed levels, even when the caller shows only the top few.
	for _, v := range levels[min(MaxDepth, len(levels)):] {
		delete(s, v.price.RatString())
	}
	out := make([]Level, min(depth, len(levels)))
	for i := range out {
		out[i] = levels[i].Level
	}
	return out, nil
}

type book struct {
	bids, asks side
	view       View
}

// apply invalidates the whole book on error. An update can never repair a gap.
func (b *book) apply(m message, at time.Time, depth int) (err error) {
	defer func() {
		if err != nil {
			*b = book{}
		}
	}()
	if len(m.Data) != 1 {
		return errors.New("expected one books event")
	}
	d := m.Data[0]
	if d.Prev == nil || d.Seq == nil || *d.Seq < 0 {
		return errors.New("missing or invalid sequence IDs")
	}
	ts, err := strconv.ParseInt(d.TS, 10, 64)
	if err != nil || ts <= 0 {
		return errors.New("invalid book timestamp")
	}
	observed := time.UnixMilli(ts).UTC()
	if age := at.Sub(observed); age > 15*time.Second || age < -2*time.Second {
		return errors.New("book timestamp outside freshness window")
	}
	switch m.Action {
	case "snapshot":
		if *d.Prev != -1 {
			return errors.New("invalid snapshot sequence")
		}
		b.bids, b.asks = side{}, side{}
		b.view.Updates = 0
	case "update":
		if b.bids == nil || *d.Prev != b.view.Sequence {
			return fmt.Errorf("book sequence gap: previous %d, expected %d", *d.Prev, b.view.Sequence)
		}
		if observed.Before(b.view.ObservedAt) {
			return errors.New("book timestamp moved backwards")
		}
		// OKX can reset the sequence to a smaller value during maintenance.
		// Equal IDs are only allowed on an empty keepalive.
		if *d.Seq == *d.Prev && len(d.Bids)+len(d.Asks) > 0 {
			return errors.New("book changed without sequence advance")
		}
		b.view.Updates++
	default:
		return errors.New("unknown books action")
	}
	b.view.Bids, err = b.bids.update(d.Bids, true, depth)
	if err != nil {
		return err
	}
	b.view.Asks, err = b.asks.update(d.Asks, false, depth)
	if err != nil {
		return err
	}
	bid, _ := new(big.Rat).SetString(b.view.Bids[0].Price)
	ask, _ := new(big.Rat).SetString(b.view.Asks[0].Price)
	if bid.Cmp(ask) >= 0 {
		return errors.New("locked or crossed order book")
	}
	b.view.ObservedAt, b.view.ReceivedAt, b.view.Sequence = observed, at.UTC(), *d.Seq
	return nil
}

// Records store the actual channel message. Replay validates it against the
// original reception time, never against today's clock.
type record struct {
	ReceivedAt time.Time       `json:"received_at"`
	Demo       bool            `json:"demo"`
	Message    json.RawMessage `json:"message"`
}
