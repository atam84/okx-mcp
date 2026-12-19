// Package portfolio values OKX balances in USDT through a graph of Spot
// markets, with exact rational arithmetic.
package portfolio

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"okx-mcp/internal/okx"
)

const (
	quote = "USDT"
	// PriceSource names where valuations come from.
	PriceSource = "OKX Spot last-traded price; market estimates, not execution quotes"
	// NotIncluded is shown with every combined portfolio so the model does not
	// present a partial view as the user's whole net worth.
	NotIncluded = "Trading-account equity includes the margin and unrealized P&L of open derivatives positions (get_positions shows them); " +
		"Simple Earn products other than Flexible, Staking, structured products, trading bots and sub-accounts are not read; " +
		"cost basis and realized P&L are not part of this total"

	// Wallet names.
	TradingWallet = "trading"
	FundingWallet = "funding"
	SavingsWallet = "simple_earn_flexible"
)

// Balance is one currency in one wallet. Total is signed: a negative total is
// a liability (borrowing in the margin account modes).
type Balance struct {
	Asset     string
	Total     string
	Available string
	Frozen    string
	// UnrealizedPnL is derivatives P&L already included in Total (trading
	// account only), in the asset itself.
	UnrealizedPnL string
	// SpotAvgCostUSD and SpotUnrealizedPnLUSD are OKX's own Spot cost
	// tracking for the trading account, in USD.
	SpotAvgCostUSD       string
	SpotUnrealizedPnLUSD string
}

func nonZero(t okx.Text) string {
	s := strings.TrimSpace(string(t))
	if n, ok := new(big.Rat).SetString(s); !ok || n.Sign() == 0 {
		return ""
	}
	return s
}

// TradingBalances reads the trading account: each currency's equity, which
// includes the unrealized P&L of positions margined in it.
func TradingBalances(b okx.AccountBalance) []Balance {
	out := make([]Balance, 0, len(b.Details))
	for _, d := range b.Details {
		total := d.Eq
		if strings.TrimSpace(string(total)) == "" {
			total = d.CashBal
		}
		out = append(out, Balance{Asset: d.Ccy, Total: string(total), Available: string(d.AvailBal), Frozen: nonZero(d.FrozenBal),
			UnrealizedPnL: nonZero(d.Upl), SpotAvgCostUSD: nonZero(d.OpenAvgPx), SpotUnrealizedPnLUSD: nonZero(d.SpotUpl)})
	}
	return out
}

// FundingBalances reads the funding account.
func FundingBalances(list []okx.FundingBalance) []Balance {
	out := make([]Balance, 0, len(list))
	for _, f := range list {
		out = append(out, Balance{Asset: f.Ccy, Total: string(f.Bal), Available: string(f.AvailBal), Frozen: nonZero(f.FrozenBal)})
	}
	return out
}

// SavingsBalances reads Simple Earn Flexible.
func SavingsBalances(list []okx.SavingsBalance) []Balance {
	out := make([]Balance, 0, len(list))
	for _, s := range list {
		out = append(out, Balance{Asset: s.Ccy, Total: string(s.Amt)})
	}
	return out
}

func parseDecimal(s string) (*big.Rat, error) {
	n, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok {
		return nil, fmt.Errorf("invalid decimal")
	}
	return n, nil
}

func format(n *big.Rat, places int) string {
	if n == nil {
		return ""
	}
	s := n.FloatString(places)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" || s == "" {
		return "0"
	}
	return s
}

// FormatRate formats a price the same way positions do.
func FormatRate(n *big.Rat) string { return format(n, 16) }

// FormatDecimal rounds n to places decimals and trims trailing zeros.
func FormatDecimal(n *big.Rat, places int) string { return format(n, places) }

func formatPtr(n *big.Rat, places int) *string {
	s := format(n, places)
	return &s
}

type edge struct {
	to   string
	rate *big.Rat
}

// Graph links currencies through Spot markets, in both directions.
type Graph map[string][]edge

// MakeGraph uses only live (or post-only) Spot instruments and their last
// traded price, with exact reciprocal rates for the reverse direction.
func MakeGraph(instruments []okx.Instrument, tickers []okx.Ticker) Graph {
	prices := make(map[string]*big.Rat, len(tickers))
	for _, t := range tickers {
		if n, err := parseDecimal(string(t.Last)); err == nil && n.Sign() > 0 {
			prices[t.InstID] = n
		}
	}
	graph := Graph{}
	for _, inst := range instruments {
		if (inst.State != "live" && inst.State != "post_only") || inst.BaseCcy == "" || inst.QuoteCcy == "" || inst.BaseCcy == inst.QuoteCcy {
			continue
		}
		price, ok := prices[inst.InstID]
		if !ok {
			continue
		}
		graph[inst.BaseCcy] = append(graph[inst.BaseCcy], edge{to: inst.QuoteCcy, rate: price})
		graph[inst.QuoteCcy] = append(graph[inst.QuoteCcy], edge{to: inst.BaseCcy, rate: new(big.Rat).Inv(price)})
	}
	// Prefer routes through highly traded reference currencies when hop count ties.
	priority := map[string]int{"USDT": 0, "USDC": 1, "BTC": 2, "ETH": 3, "OKB": 4}
	score := func(asset string) int {
		if n, ok := priority[asset]; ok {
			return n
		}
		return 100
	}
	for _, neighbors := range graph {
		sort.Slice(neighbors, func(i, j int) bool {
			a, b := score(neighbors[i].to), score(neighbors[j].to)
			if a != b {
				return a < b
			}
			return neighbors[i].to < neighbors[j].to
		})
	}
	return graph
}

// QuoteRate searches shortest routes of at most three markets; it does not
// assume USDC or other stablecoins are worth exactly one USDT.
func (g Graph) QuoteRate(asset string) (*big.Rat, []string, bool) {
	if asset == quote {
		return big.NewRat(1, 1), []string{quote}, true
	}
	type state struct {
		asset string
		rate  *big.Rat
		path  []string
	}
	queue := []state{{asset: asset, rate: big.NewRat(1, 1), path: []string{asset}}}
	seen := map[string]bool{asset: true}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if len(current.path) > 3 {
			continue
		} // three hops max: path length <= 4
		for _, e := range g[current.asset] {
			if seen[e.to] {
				continue
			}
			rate := new(big.Rat).Mul(current.rate, e.rate)
			path := append(append([]string(nil), current.path...), e.to)
			if e.to == quote {
				return rate, path, true
			}
			seen[e.to] = true
			queue = append(queue, state{asset: e.to, rate: rate, path: path})
		}
	}
	return nil, nil, false
}

// valuedFirst orders by value, highest first, with unpriced assets last and
// ties broken by asset name.
func valuedFirst(a, b *big.Rat, assetA, assetB string) bool {
	if a == nil && b != nil {
		return false
	}
	if b == nil && a != nil {
		return true
	}
	if a != nil && b != nil && a.Cmp(b) != 0 {
		return a.Cmp(b) > 0
	}
	return assetA < assetB
}

func allocationPct(value, total *big.Rat) *string {
	if value == nil || total.Sign() == 0 {
		return nil
	}
	pct := new(big.Rat).Quo(new(big.Rat).Mul(value, big.NewRat(100, 1)), total)
	return formatPtr(pct, 2)
}

// Position is one currency of one wallet, valued.
type Position struct {
	Asset                string   `json:"asset"`
	Quantity             string   `json:"quantity,omitempty" jsonschema:"total in the wallet; negative for a liability"`
	Available            string   `json:"available,omitempty"`
	Frozen               string   `json:"frozen,omitempty" jsonschema:"held by open orders or as margin"`
	UnrealizedPnL        string   `json:"unrealized_pnl,omitempty" jsonschema:"trading account: unrealized P&L of derivatives positions margined in this asset, already included in quantity"`
	SpotAvgCostUSD       string   `json:"spot_avg_cost_usd,omitempty" jsonschema:"trading account: OKX's average cost of the Spot holding, in USD"`
	SpotUnrealizedPnLUSD string   `json:"spot_unrealized_pnl_usd,omitempty" jsonschema:"trading account: OKX's unrealized P&L of the Spot holding against that average cost, in USD"`
	PriceUSDT            *string  `json:"price_usdt"`
	ValueUSDT            *string  `json:"value_usdt"`
	AllocationPct        *string  `json:"allocation_pct" jsonschema:"share of this wallet's valued total, in percent"`
	ConversionPath       []string `json:"conversion_path,omitempty"`
	Valued               bool     `json:"valued"`
}

// Snapshot is one wallet's balances valued in USDT.
type Snapshot struct {
	GeneratedAt        time.Time  `json:"generated_at"`
	Scope              string     `json:"scope"`
	QuoteCurrency      string     `json:"quote_currency"`
	PriceSource        string     `json:"price_source"`
	TotalEstimatedUSDT string     `json:"total_estimated_usdt,omitempty"`
	AmountsHidden      bool       `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	PartialValuation   bool       `json:"partial_valuation"`
	UnpricedAssets     []string   `json:"unpriced_assets"`
	Positions          []Position `json:"positions"`
}

type intermediate struct {
	Position Position
	amount   *big.Rat
}

// Build values one wallet's balances. scope names the wallet.
func Build(scope string, balances []Balance, graph Graph, now time.Time) (Snapshot, error) {
	snap := Snapshot{
		GeneratedAt: now.UTC(), Scope: scope, QuoteCurrency: quote, PriceSource: PriceSource,
		UnpricedAssets: []string{}, Positions: []Position{},
	}
	entries := []intermediate{}
	total := new(big.Rat)
	for _, b := range balances {
		amount, err := parseDecimal(b.Total)
		if err != nil {
			return Snapshot{}, fmt.Errorf("asset %q: invalid balance", b.Asset)
		}
		if amount.Sign() == 0 {
			continue
		}
		if b.Asset == "" {
			return Snapshot{}, errors.New("empty asset name")
		}
		pos := Position{Asset: b.Asset, Quantity: format(amount, 24), Available: b.Available, Frozen: b.Frozen,
			UnrealizedPnL: b.UnrealizedPnL, SpotAvgCostUSD: b.SpotAvgCostUSD, SpotUnrealizedPnLUSD: b.SpotUnrealizedPnLUSD}
		row := intermediate{Position: pos}
		if rate, path, ok := graph.QuoteRate(b.Asset); ok {
			value := new(big.Rat).Mul(amount, rate)
			row.Position.PriceUSDT = formatPtr(rate, 16)
			row.Position.ValueUSDT = formatPtr(value, 12)
			row.Position.ConversionPath = path
			row.Position.Valued = true
			row.amount = value
			total.Add(total, value)
		} else {
			snap.UnpricedAssets = append(snap.UnpricedAssets, b.Asset)
		}
		entries = append(entries, row)
	}
	sort.Slice(entries, func(i, j int) bool {
		return valuedFirst(entries[i].amount, entries[j].amount, entries[i].Position.Asset, entries[j].Position.Asset)
	})
	for _, e := range entries {
		e.Position.AllocationPct = allocationPct(e.amount, total)
		snap.Positions = append(snap.Positions, e.Position)
	}
	sort.Strings(snap.UnpricedAssets)
	snap.PartialValuation = len(snap.UnpricedAssets) > 0
	snap.TotalEstimatedUSDT = format(total, 12)
	return snap, nil
}

// HideAmounts removes quantities, values and the total, keeping prices and
// allocation percentages, for users who do not want amounts sent to a model.
func (s *Snapshot) HideAmounts() {
	s.AmountsHidden = true
	s.TotalEstimatedUSDT = ""
	for i := range s.Positions {
		p := &s.Positions[i]
		p.Quantity, p.Available, p.Frozen, p.UnrealizedPnL, p.SpotUnrealizedPnLUSD, p.ValueUSDT = "", "", "", "", "", nil
	}
}

// Wallet is one source of balances for a combined portfolio.
type Wallet struct {
	Name     string
	Balances []Balance
}

type WalletQuantity struct {
	Wallet   string `json:"wallet"`
	Quantity string `json:"quantity,omitempty"`
}

// Holding is one asset summed across wallets.
type Holding struct {
	Asset          string           `json:"asset"`
	Quantity       string           `json:"quantity,omitempty"`
	Wallets        []WalletQuantity `json:"wallets"`
	PriceUSDT      *string          `json:"price_usdt"`
	ValueUSDT      *string          `json:"value_usdt"`
	AllocationPct  *string          `json:"allocation_pct" jsonschema:"share of the portfolio's valued total, in percent"`
	ConversionPath []string         `json:"conversion_path,omitempty"`
	Valued         bool             `json:"valued"`
}

// Portfolio combines several wallets into one valued list of holdings.
type Portfolio struct {
	GeneratedAt        time.Time `json:"generated_at"`
	QuoteCurrency      string    `json:"quote_currency"`
	PriceSource        string    `json:"price_source"`
	WalletsIncluded    []string  `json:"wallets_included"`
	NotIncluded        string    `json:"not_included"`
	TotalEstimatedUSDT string    `json:"total_estimated_usdt,omitempty"`
	AmountsHidden      bool      `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
	PartialValuation   bool      `json:"partial_valuation"`
	UnpricedAssets     []string  `json:"unpriced_assets"`
	Holdings           []Holding `json:"holdings"`
	Warnings           []string  `json:"warnings" jsonschema:"wallets that could not be read and are missing from the total"`
}

// BuildPortfolio sums each asset across wallets and values it once.
func BuildPortfolio(wallets []Wallet, graph Graph, now time.Time) (Portfolio, error) {
	p := Portfolio{
		GeneratedAt: now.UTC(), QuoteCurrency: quote, PriceSource: PriceSource, NotIncluded: NotIncluded,
		WalletsIncluded: []string{}, UnpricedAssets: []string{}, Holdings: []Holding{}, Warnings: []string{},
	}
	type accumulator struct {
		total   *big.Rat
		wallets []WalletQuantity
	}
	assets := map[string]*accumulator{}
	for _, w := range wallets {
		p.WalletsIncluded = append(p.WalletsIncluded, w.Name)
		for _, b := range w.Balances {
			amount, err := parseDecimal(b.Total)
			if err != nil {
				return Portfolio{}, fmt.Errorf("%s wallet: asset %q: invalid balance", w.Name, b.Asset)
			}
			if amount.Sign() == 0 {
				continue
			}
			if b.Asset == "" {
				return Portfolio{}, fmt.Errorf("%s wallet: empty asset name", w.Name)
			}
			acc, ok := assets[b.Asset]
			if !ok {
				acc = &accumulator{total: new(big.Rat)}
				assets[b.Asset] = acc
			}
			acc.total.Add(acc.total, amount)
			acc.wallets = append(acc.wallets, WalletQuantity{Wallet: w.Name, Quantity: format(amount, 24)})
		}
	}

	type row struct {
		holding Holding
		value   *big.Rat
	}
	rows := []row{}
	total := new(big.Rat)
	for asset, acc := range assets {
		if acc.total.Sign() == 0 {
			continue
		}
		r := row{holding: Holding{Asset: asset, Quantity: format(acc.total, 24), Wallets: acc.wallets}}
		if rate, path, ok := graph.QuoteRate(asset); ok {
			r.value = new(big.Rat).Mul(acc.total, rate)
			r.holding.PriceUSDT = formatPtr(rate, 16)
			r.holding.ValueUSDT = formatPtr(r.value, 12)
			r.holding.ConversionPath = path
			r.holding.Valued = true
			total.Add(total, r.value)
		} else {
			p.UnpricedAssets = append(p.UnpricedAssets, asset)
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		return valuedFirst(rows[i].value, rows[j].value, rows[i].holding.Asset, rows[j].holding.Asset)
	})
	for _, r := range rows {
		r.holding.AllocationPct = allocationPct(r.value, total)
		p.Holdings = append(p.Holdings, r.holding)
	}
	sort.Strings(p.UnpricedAssets)
	p.PartialValuation = len(p.UnpricedAssets) > 0
	p.TotalEstimatedUSDT = format(total, 12)
	return p, nil
}

// HideAmounts removes quantities, values and the total; see Snapshot.HideAmounts.
func (p *Portfolio) HideAmounts() {
	p.AmountsHidden = true
	p.TotalEstimatedUSDT = ""
	for i := range p.Holdings {
		h := &p.Holdings[i]
		h.Quantity, h.ValueUSDT = "", nil
		for j := range h.Wallets {
			h.Wallets[j].Quantity = ""
		}
	}
}
