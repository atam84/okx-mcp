// Package alerts detects crossings on chronological public Spot ticks.
package alerts

import (
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"strings"

	"okx-mcp/internal/localdata"
	"okx-mcp/internal/orderbook"
)

type Rule struct {
	ID        string `json:"id"`
	Pair      string `json:"pair"`
	Direction string `json:"direction"`
	Threshold string `json:"threshold"`
}
type Tick struct {
	Pair  string `json:"pair"`
	At    int64  `json:"at_ms"`
	Price string `json:"price"`
}
type Event struct {
	Rule
	At    int64  `json:"at_ms"`
	Price string `json:"price"`
}
type State struct {
	Version int             `json:"alerts_version"`
	Rules   []Rule          `json:"rules"`
	Last    map[string]Tick `json:"last"`
	Events  []Event         `json:"events"`
}

var plain = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)

func price(raw string) *big.Rat {
	if !plain.MatchString(raw) {
		return nil
	}
	p, _ := new(big.Rat).SetString(raw)
	if p.Sign() <= 0 {
		return nil
	}
	return p
}
func Pairs(rules []Rule) ([]string, error) {
	if len(rules) == 0 || len(rules) > 100 {
		return nil, fmt.Errorf("require 1 to 100 price rules")
	}
	ids := map[string]bool{}
	var pairs []string
	for _, r := range rules {
		id, err := orderbook.NormalizePair(r.Pair)
		if err != nil || r.Pair != id || strings.TrimSpace(r.ID) == "" || len(r.ID) > 80 || ids[r.ID] || r.Direction != "up" && r.Direction != "down" || price(r.Threshold) == nil {
			return nil, fmt.Errorf("invalid threshold, direction, pair or duplicate rule ID")
		}
		ids[r.ID] = true
		if !slices.Contains(pairs, id) {
			pairs = append(pairs, id)
		}
	}
	return pairs, nil
}
func (s State) validate() error {
	pairs, err := Pairs(s.Rules)
	if err != nil || s.Version != 1 || s.Last == nil || len(s.Events) > 200 {
		return fmt.Errorf("invalid alert state")
	}
	for id, t := range s.Last {
		if !slices.Contains(pairs, id) || t.Pair != id || t.At <= 0 || price(t.Price) == nil {
			return fmt.Errorf("invalid stored tick")
		}
	}
	for _, e := range s.Events {
		if !slices.Contains(s.Rules, e.Rule) || e.At <= 0 || e.At > s.Last[e.Pair].At || price(e.Price) == nil {
			return fmt.Errorf("invalid stored event")
		}
	}
	return nil
}
func Load(path string) (State, error) {
	var s State
	if err := localdata.Read(path, &s); err != nil {
		return State{}, err
	}
	return s, s.validate()
}
func Process(path string, rules []Rule, ticks []Tick) ([]Event, error) {
	pairs, err := Pairs(rules)
	if err != nil {
		return nil, err
	}
	if len(ticks) == 0 || len(ticks) > 10000 {
		return nil, fmt.Errorf("require 1 to 10000 ticks")
	}
	var events []Event
	_, err = localdata.Update(path, func(s *State, fresh bool) error {
		if fresh {
			*s = State{Version: 1, Rules: rules, Last: map[string]Tick{}, Events: []Event{}}
		} else if err := s.validate(); err != nil {
			return err
		} else if !slices.Equal(s.Rules, rules) {
			return fmt.Errorf("use new state file for changed rules")
		}
		for _, t := range ticks {
			prev, exists := s.Last[t.Pair]
			cur := price(t.Price)
			if cur == nil || !slices.Contains(pairs, t.Pair) || t.At <= 0 || t.At > 253402300799999 || t.At < prev.At || t.At == prev.At && t != prev {
				return fmt.Errorf("invalid, stale or conflicting tick")
			}
			s.Last[t.Pair] = t
			if !exists || prev == t {
				continue
			}
			old := price(prev.Price)
			for _, r := range rules {
				if r.Pair != t.Pair {
					continue
				}
				target := price(r.Threshold)
				up := old.Cmp(target) < 0 && cur.Cmp(target) >= 0
				down := old.Cmp(target) > 0 && cur.Cmp(target) <= 0
				if r.Direction == "up" && up || r.Direction == "down" && down {
					events = append(events, Event{r, t.At, t.Price})
				}
			}
		}
		s.Events = append(s.Events, events...)
		if len(s.Events) > 200 {
			s.Events = s.Events[len(s.Events)-200:]
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return events, nil
}
