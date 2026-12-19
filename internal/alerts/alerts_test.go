package alerts

import (
	"path/filepath"
	"testing"
)

func TestThresholdRearm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	pair := "BTC-USDT"
	rules := []Rule{{"high", pair, "up", "10"}, {"low", pair, "down", "9"}}
	batch := func(want string, ticks ...Tick) {
		t.Helper()
		events, err := Process(path, rules, ticks)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for _, e := range events {
			got += e.ID
		}
		if got != want {
			t.Fatal(events, want)
		}
	}
	batch("", Tick{pair, 1, "11"}, Tick{pair, 2, "11"})
	batch("low", Tick{pair, 3, "8"}, Tick{pair, 3, "8"})
	batch("high", Tick{pair, 4, "10"}, Tick{pair, 5, "10.0"}, Tick{pair, 6, "12"})
	batch("high", Tick{pair, 7, "9.9"}, Tick{pair, 8, "10.00000000000000001"})
	for _, bad := range []Tick{{pair, 7, "9"}, {pair, 8, "9"}, {pair, 9, "0"}, {"ETH-USDT", 9, "9"}} {
		if _, err := Process(path, rules, []Tick{bad}); err == nil {
			t.Fatal(bad)
		}
	}
	rules[0].Threshold = "11"
	if _, err := Process(path, rules, []Tick{{pair, 10, "8"}}); err == nil {
		t.Fatal("changed rule")
	}
	s, err := Load(path)
	if err != nil || len(s.Events) != 3 || s.Last[pair].At != 8 {
		t.Fatal(s, err)
	}
}
func TestThresholdRules(t *testing.T) {
	r := Rule{"one", "BTC-USDT", "up", "10"}
	if _, err := Pairs([]Rule{r, r}); err == nil {
		t.Fatal("duplicate")
	}
	for _, bad := range []Rule{{"", "BTC-USDT", "up", "10"}, {"one", "BTC-USDT", "bad", "10"}, {"one", "BTC-USDT", "down", "1e10"}, {"one", "BTC-USD-SWAP", "down", "1"}} {
		if _, err := Pairs([]Rule{bad}); err == nil {
			t.Fatal(bad)
		}
	}
}
