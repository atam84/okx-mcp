package journal

import (
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
)

func TestParseBudgets(t *testing.T) {
	b, err := ParseBudgets([]byte(`{"T-": {"allow_new_buys": false}, "g": {"max_open_usdt": "100"},
		"F-": {"max_open_usdt": "60", "max_new_usdt_per_day": "60.5"}, "default": {"max_open_usdt": "0"}}`))
	if err != nil || b.Empty() {
		t.Fatal(b, err)
	}
	for strategy, want := range map[string]string{"T": "t", "t": "t", "G": "g", "F": "f", "untagged": DefaultBudget, "X": DefaultBudget} {
		if got, ok := b.key(strategy); !ok || got != want {
			t.Errorf("%s: %s", strategy, got)
		}
	}
	if b, _ := ParseBudgets([]byte(`{}`)); !b.Empty() {
		t.Fatal("empty file")
	}
	if b, _ := ParseBudgets([]byte(`{"T-": {}}`)); func() bool { _, ok := b.key("G"); return ok }() {
		t.Fatal("without default, other strategies have no budget")
	}
	for _, bad := range []string{`[]`, `{"T-ARB": {}}`, `{"": {}}`, `{"T-": {"max_open": "1"}}`, `{"T-": {"max_open_usdt": 100}}`,
		`{"T-": {"max_open_usdt": "-1"}}`, `{"T-": {"max_open_usdt": "1e3"}}`, `{"T-": {"max_open_usdt": "1/3"}}`, `{"T-": {}, "t": {}}`,
		`{"T-": {"allow_new_buys": "no"}}`} {
		if _, err := ParseBudgets([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	path := filepath.Join(t.TempDir(), "budgets.json")
	if _, err := LoadBudgets(path); err == nil || !strings.Contains(err.Error(), "budgets file") {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"T-": {"allow_new_buys": false}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if b, err := LoadBudgets(path); err != nil || b.Empty() {
		t.Fatal(err)
	}
}

func TestBudgetUseAndCheck(t *testing.T) {
	ms := now.UnixMilli()
	old := now.Add(-48 * time.Hour).UnixMilli()
	entries := Resolve([]datastore.JournalOrder{
		// G: 2 SOL held at cost 200.2 (two days ago), an open new buy of 1 at 90 half filled today.
		{Kind: "order", OrderID: "g1", Instrument: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", Tag: "G-SOL-1", State: "filled",
			Size: "2", Filled: "2", Price: "100", AvgPrice: "100", SizeUnit: "base", CreatedMS: old},
		{Kind: "order", OrderID: "g2", Instrument: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", Tag: "G-SOL-2", State: "partially_filled",
			Size: "1", Filled: "0.5", Price: "90", SizeUnit: "base", CreatedMS: ms - 1000},
		// G: a pending trigger buy and a buy-back that closes a sale, neither counted twice nor as new.
		{Kind: "algo", OrderID: "g3", Instrument: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", Tag: "G-SOL-3", State: "live",
			Size: "0.1", TriggerPrice: "80", SizeUnit: "base", CreatedMS: ms - 2000},
		{Kind: "order", OrderID: "g4", Instrument: "SOL-USDT", InstType: okx.InstSpot, Side: "buy", Tag: "G-SOL-4", Closes: "s9", State: "live",
			Size: "1", Price: "95", SizeUnit: "base", CreatedMS: ms - 3000},
		// F: a market buy of 30 USDT filled an hour ago, at 0.5 for 60 coins.
		{Kind: "order", OrderID: "f1", Instrument: "ARB-USDT", InstType: okx.InstSpot, Side: "buy", Tag: "F-ARB-1", State: "filled",
			Size: "30", Filled: "60", AvgPrice: "0.5", SizeUnit: "quote", CreatedMS: ms - 3600_000},
		// Untagged, and a pair not quoted in USDT, left out.
		{Kind: "order", OrderID: "u1", Instrument: "OP-USDT", InstType: okx.InstSpot, Side: "buy", State: "live", Size: "10", Price: "1", SizeUnit: "base", CreatedMS: ms},
		{Kind: "order", OrderID: "e1", Instrument: "ETH-BTC", InstType: okx.InstSpot, Side: "buy", Tag: "G-ETH-1", State: "live", Size: "1", Price: "0.03", SizeUnit: "base", CreatedMS: ms},
	}, nil)
	fills := []datastore.JournalFill{
		fill("1", "g1", "SOL-USDT", "buy", "100", "2", "-0.2", "USDT", old),
		fill("2", "f1", "ARB-USDT", "buy", "0.5", "60", "-0.06", "ARB", ms-3600_000),
	}
	b, err := ParseBudgets([]byte(`{"T-": {"allow_new_buys": false}, "G-": {"max_open_usdt": "260"},
		"F-": {"max_open_usdt": "100", "max_new_usdt_per_day": "60"}, "default": {"max_new_usdt_per_day": "15"}}`))
	if err != nil {
		t.Fatal(err)
	}
	use := b.BudgetUse(entries, fills, nil, now)
	// G open: 200.2 inventory + 0.5 x 90 unfilled + 0.1 x 80 pending = 253.2; new today: 90 + 8.
	if g := use["g"]; g.Open.RatString() != "1266/5" || g.New24h.RatString() != "98" {
		t.Fatalf("G %s %s", g.Open.FloatString(2), g.New24h.FloatString(2))
	}
	// F: the filled market buy, inventory 30 at cost (coin fee kept in the quantity), and 30 of new buys.
	if f := use["f"]; f.Open.FloatString(2) != "30.00" || f.New24h.FloatString(2) != "30.00" {
		t.Fatalf("F %s %s", f.Open.FloatString(2), f.New24h.FloatString(2))
	}
	if d := use[DefaultBudget]; d.New24h.FloatString(2) != "10.00" || !d.members[Untagged] {
		t.Fatalf("default %+v", d)
	}

	v := func(x int64) *big.Rat { return big.NewRat(x, 1) }
	cases := []struct {
		buys []Buy
		want string
	}{
		{[]Buy{{Strategy: "T", ValueUSDT: v(1)}}, "strategy budget T refuses new buys"},
		{[]Buy{{Strategy: "T", FollowUp: true, ValueUSDT: v(1000)}}, ""},
		{[]Buy{{Strategy: "G", ValueUSDT: v(6)}}, ""},
		{[]Buy{{Strategy: "G", ValueUSDT: v(7)}}, "strategy budget G: 253.2 USDT open plus this buy's 7 exceeds max_open_usdt 260"},
		{[]Buy{{Strategy: "G", ValueUSDT: v(4)}, {Strategy: "G", ValueUSDT: v(4)}}, "exceeds max_open_usdt"},
		{[]Buy{{Strategy: "F", ValueUSDT: v(30)}}, ""},
		{[]Buy{{Strategy: "F", ValueUSDT: v(31)}}, "strategy budget F: 30 USDT of new buys in the last 24 hours plus this buy's 31 exceeds max_new_usdt_per_day 60"},
		{[]Buy{{Strategy: "untagged", ValueUSDT: v(5)}, {Strategy: "X", ValueUSDT: v(1)}}, "strategy budget default"},
		{[]Buy{{Strategy: "X", ValueUSDT: v(5)}}, ""},
	}
	for _, c := range cases {
		err := b.Check(b.BudgetUse(entries, fills, nil, now), c.buys, false)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%+v: %v", c.buys, err)
		}
	}
	if err := b.Check(b.BudgetUse(entries, fills, nil, now), []Buy{{Strategy: "G", ValueUSDT: v(7)}}, true); err == nil || strings.ContainsAny(err.Error(), "0123456789") {
		t.Fatalf("hidden %v", err)
	}
	// After 24 hours only what is open still counts.
	later := b.BudgetUse(entries, fills, nil, now.Add(25*time.Hour))
	if later["f"].New24h.Sign() != 0 || later["g"].Open.FloatString(2) != "253.20" {
		t.Fatalf("later %s %s", later["f"].New24h.FloatString(2), later["g"].Open.FloatString(2))
	}

	views := b.Views(use, false)
	if len(views) != 4 || views[0].Budget != "F" || views[3].Budget != DefaultBudget || views[1].OpenUSDT != "253.2" || views[1].MaxOpenUSDT != "260" ||
		views[2].AllowNewBuys || !views[2].AllowFollowUpBuys || views[0].NewUSDT24h != "30" || len(views[3].Strategies) != 1 {
		t.Fatalf("%+v", views)
	}
	if hidden := b.Views(use, true); hidden[1].OpenUSDT != "" || hidden[1].MaxOpenUSDT != "" {
		t.Fatalf("%+v", hidden)
	}
}
