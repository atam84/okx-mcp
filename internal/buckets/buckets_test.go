package buckets

import (
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func rat(s string) *big.Rat {
	n, ok := new(big.Rat).SetString(s)
	if !ok {
		panic(s)
	}
	return n
}

func eq(t *testing.T, what string, got *big.Rat, want string) {
	t.Helper()
	if got == nil || got.Cmp(rat(want)) != 0 {
		t.Errorf("%s = %v, want %s", what, got, want)
	}
}

var t0 = time.Date(2026, 10, 19, 0, 0, 0, 0, time.UTC) // a Monday

func TestReplayAverageCost(t *testing.T) {
	fills := []Fill{
		// Out of order on purpose: Replay sorts by time.
		{Time: t0.Add(48 * time.Hour), Order: "X#2", Qty: rat("0.05"), Value: rat("4900"), FeeUSDT: rat("5")},
		{Time: t0.Add(24 * time.Hour), Order: "X#1", Buy: true, Qty: rat("0.1"), Value: rat("9400"), FeeUSDT: rat("10")},
		{Time: t0.Add(49 * time.Hour), Order: "X#2", Qty: rat("0.05"), Value: rat("4900"), FeeUSDT: rat("5")},
		{Time: t0.Add(72 * time.Hour), Order: "X#3", Qty: rat("0.02"), Value: rat("1820"), FeeUSDT: rat("0.7")},
	}
	l := Replay(rat("0.1"), rat("90000"), fills)
	// Opening 0.1 at 90000 plus 0.1 for 9410: 0.2 for 18410, average 92050.
	// Order 2 sells 0.1 for 9790 net: +585. Order 3 sells 0.02 for 1819.3: -21.7.
	if len(l.Sales) != 2 || l.Sales[0].Order != "X#2" || l.Sales[1].Order != "X#3" {
		t.Fatalf("fills of one order must form one sale: %+v", l.Sales)
	}
	eq(t, "order 2 P&L", l.Sales[0].PnL, "585")
	eq(t, "order 3 P&L", l.Sales[1].PnL, "-21.7")
	eq(t, "realized", l.Realized, "563.3")
	eq(t, "quantity", l.Quantity, "0.08")
	eq(t, "average cost", l.AvgCost(), "92050")
	eq(t, "unmatched", l.Unmatched, "0")
	if !l.Sales[0].Time.Equal(t0.Add(49 * time.Hour)) {
		t.Errorf("a sale's time is its last fill: %v", l.Sales[0].Time)
	}
	if len(l.Fees) != 4 {
		t.Errorf("one fee per fill, got %d", len(l.Fees))
	}
}

func TestReplayBaseFeeAndUnmatchedSale(t *testing.T) {
	fills := []Fill{
		// Buy 10 for 100 with a 0.01 commission in the coin: 9.99 arrive.
		{Time: t0.Add(time.Hour), Order: "A#1", Buy: true, Qty: rat("10"), Value: rat("100"), BaseFee: rat("0.01")},
		// Sell 15 of the 9.99 held for 300: 5.01 have no cost.
		{Time: t0.Add(2 * time.Hour), Order: "A#2", Qty: rat("15"), Value: rat("300")},
	}
	l := Replay(new(big.Rat), rat("1"), fills)
	eq(t, "quantity", l.Quantity, "0")
	eq(t, "unmatched", l.Unmatched, "5.01")
	// 9.99/15 of 300 = 199.8 against a cost of 100.
	eq(t, "realized", l.Realized, "99.8")
	eq(t, "buy fee in USDT", l.Fees[0].Amount, "0.1")
	if l.AvgCost() != nil {
		t.Error("no average cost without a position")
	}
}

func TestWeekly(t *testing.T) {
	if got := WeekStart(time.Date(2026, 11, 1, 23, 0, 0, 0, time.UTC)); !got.Equal(time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("Sunday belongs to the week starting the Monday before: %v", got)
	}
	if got := WeekStart(t0); !got.Equal(t0) {
		t.Errorf("Monday starts its own week: %v", got)
	}
	sales := []Sale{
		{Time: t0.Add(8 * 24 * time.Hour), PnL: rat("50")},
		{Time: t0.Add(9 * 24 * time.Hour), PnL: rat("-20")},
		{Time: t0.Add(-time.Hour), PnL: rat("999")}, // before the first week: ignored
	}
	fees := []DatedAmount{{Time: t0.Add(time.Hour), Amount: rat("1.5")}}
	weeks := Weekly(sales, fees, t0.Add(3*time.Hour), t0.Add(10*24*time.Hour), 12)
	if len(weeks) != 2 || !weeks[0].Start.Equal(t0.AddDate(0, 0, 7)) || !weeks[1].Start.Equal(t0) {
		t.Fatalf("expected two weeks, newest first: %+v", weeks)
	}
	eq(t, "week 2 realized", weeks[0].Realized, "30")
	if weeks[0].Orders != 2 || weeks[0].Wins != 1 || weeks[0].Losses != 1 {
		t.Errorf("week 2 counts: %+v", weeks[0])
	}
	eq(t, "week 1 realized", weeks[1].Realized, "0")
	eq(t, "week 1 fees", weeks[1].Fees, "1.5")
	if got := Weekly(nil, nil, t0, t0.AddDate(0, 0, 100), 3); len(got) != 3 {
		t.Errorf("max weeks not applied: %d", len(got))
	}
}

func TestConfigSaveLoadAndValidate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "conf")
	path := filepath.Join(dir, "buckets.json")
	if _, err := Load(path); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("missing file: %v", err)
	}
	cfg := Config{Core: []string{"BTC"}, Trading: []string{"SUI", "USDT"}, WeeklyTargetUSDT: "100",
		Openings: map[string]Opening{"SUI": {Since: t0, Quantity: "1434.9", PriceUSDT: "0.9"}, "USDT": {Since: t0, Quantity: "0", PriceUSDT: "1"}}}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(path)
		if st.Mode().Perm() != 0600 {
			t.Errorf("bucket file mode %v, want 0600", st.Mode().Perm())
		}
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Bucket("BTC") != "core" || got.Bucket("SUI") != "trading" || got.Bucket("ADA") != "unassigned" || got.Openings["SUI"].Quantity != "1434.9" {
		t.Fatalf("round trip lost data: %+v", got)
	}

	bad := []struct {
		name string
		edit func(*Config)
		want string
	}{
		{"overlap", func(c *Config) { c.Core = append(c.Core, "SUI") }, "both"},
		{"no opening", func(c *Config) { c.Trading = append(c.Trading, "ADA") }, "no opening"},
		{"stray opening", func(c *Config) { c.Openings["ETH"] = Opening{Since: t0, Quantity: "1", PriceUSDT: "1"} }, "not a trading asset"},
		{"zero price", func(c *Config) { c.Openings["SUI"] = Opening{Since: t0, Quantity: "1", PriceUSDT: "0"} }, "opening price"},
		{"negative target", func(c *Config) { c.WeeklyTargetUSDT = "-5" }, "target"},
	}
	for _, tc := range bad {
		c, _ := Load(path)
		tc.edit(&c)
		if err := Save(path, c); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want an error containing %q", tc.name, err, tc.want)
		}
	}
}

func TestParseAssets(t *testing.T) {
	got, err := ParseAssets(" btc, eth,,BTC ")
	if err != nil || strings.Join(got, ",") != "BTC,ETH" {
		t.Fatalf("got %v %v", got, err)
	}
	if _, err := ParseAssets("BTC;ETH"); err == nil {
		t.Error("separators other than commas must be refused")
	}
}
