package portfolio

import (
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"ro-binance-mcp/internal/binance"
)

const (
	quote       = "USDT"
	priceSource = "Binance Spot last-traded ticker price; market estimates, not execution quotes"
	// NotIncluded is shown with every combined portfolio so the model does not
	// present a partial view as the user's whole net worth.
	NotIncluded = "Margin, Futures (USDⓈ-M Futures are read separately by get_futures_positions), Options, Simple Earn Locked, Staking, " +
		"Trading Bots, Copy Trading and sub-accounts are not in this total; cost basis and P&L are not available"
	// EarnWallet names Simple Earn Flexible balances. Binance lists them in the
	// Spot account as the underlying asset prefixed with "LD": LDBTC holds BTC.
	EarnWallet = "simple_earn_flexible"
)

func parsePositiveDecimal(s string) (*big.Rat, error) {
	n, ok := new(big.Rat).SetString(strings.TrimSpace(s))
	if !ok || n.Sign() < 0 {
		return nil, fmt.Errorf("invalid nonnegative decimal")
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

type Graph map[string][]edge

// MakeGraph uses only currently TRADING pairs and their reported last price.
// It creates both directions using exact rational reciprocal arithmetic.
func MakeGraph(symbols []binance.Symbol, tickers []binance.Ticker) Graph {
	prices := make(map[string]*big.Rat, len(tickers))
	for _, t := range tickers {
		n, err := parsePositiveDecimal(t.Price)
		if err == nil && n.Sign() > 0 {
			prices[t.Symbol] = n
		}
	}
	graph := Graph{}
	for _, s := range symbols {
		if s.Status != "TRADING" || s.BaseAsset == "" || s.QuoteAsset == "" || s.BaseAsset == s.QuoteAsset {
			continue
		}
		price, ok := prices[s.Symbol]
		if !ok {
			continue
		}
		graph[s.BaseAsset] = append(graph[s.BaseAsset], edge{to: s.QuoteAsset, rate: price})
		inverse := new(big.Rat).Inv(price)
		graph[s.QuoteAsset] = append(graph[s.QuoteAsset], edge{to: s.BaseAsset, rate: inverse})
	}
	// Prefer routes through highly traded reference currencies when hop count ties.
	priority := map[string]int{"USDT": 0, "USDC": 1, "FDUSD": 2, "BTC": 3, "ETH": 4, "BNB": 5}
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

// QuoteRate searches shortest routes of at most three markets; does not assume
// USDC, FDUSD, or other stablecoins are permanently equal to USDT.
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

// EarnUnderlying reports the asset that a Simple Earn Flexible balance holds,
// one for one. A balance counts as one only when its name starts with "LD",
// it has no price of its own and the rest of its name has one, so a listed
// asset such as LDO keeps its own price.
func (g Graph) EarnUnderlying(asset string) (string, bool) {
	if len(asset) <= 2 || !strings.HasPrefix(asset, "LD") {
		return "", false
	}
	if _, _, ok := g.QuoteRate(asset); ok {
		return "", false
	}
	underlying := asset[2:]
	if _, _, ok := g.QuoteRate(underlying); !ok {
		return "", false
	}
	return underlying, true
}

// balanceTotal sums every part of a balance. Freeze and Withdrawing are
// optional because only the Funding wallet reports them.
func balanceTotal(b binance.Balance) (*big.Rat, error) {
	total := new(big.Rat)
	parts := []struct{ name, value string }{{"free", b.Free}, {"locked", b.Locked}, {"freeze", b.Freeze}, {"withdrawing", b.Withdrawing}}
	for i, part := range parts {
		if part.value == "" && i >= 2 {
			continue
		}
		n, err := parsePositiveDecimal(part.value)
		if err != nil {
			return nil, fmt.Errorf("asset %q invalid %s balance: %w", b.Asset, part.name, err)
		}
		total.Add(total, n)
	}
	return total, nil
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

type Position struct {
	Asset          string   `json:"asset"`
	Free           string   `json:"free,omitempty"`
	Locked         string   `json:"locked,omitempty"`
	Freeze         string   `json:"freeze,omitempty"`
	Withdrawing    string   `json:"withdrawing,omitempty"`
	Quantity       string   `json:"quantity,omitempty"`
	PriceUSDT      *string  `json:"price_usdt"`
	ValueUSDT      *string  `json:"value_usdt"`
	AllocationPct  *string  `json:"allocation_pct" jsonschema:"share of this wallet's valued total, in percent"`
	ConversionPath []string `json:"conversion_path,omitempty"`
	EarnUnderlying string   `json:"simple_earn_underlying,omitempty" jsonschema:"set when the balance is a Simple Earn Flexible position (an LD-prefixed asset): the asset it holds one for one, which prices it"`
	Valued         bool     `json:"valued"`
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

// Build values one wallet's balances. scope names the wallet ("spot", "funding").
func Build(scope string, balances []binance.Balance, graph Graph, now time.Time) (Snapshot, error) {
	snap := Snapshot{
		GeneratedAt: now.UTC(), Scope: scope, QuoteCurrency: quote, PriceSource: priceSource,
		UnpricedAssets: []string{}, Positions: []Position{},
	}
	entries := []intermediate{}
	total := new(big.Rat)
	for _, b := range balances {
		amount, err := balanceTotal(b)
		if err != nil {
			return Snapshot{}, err
		}
		if amount.Sign() == 0 {
			continue
		}
		if b.Asset == "" {
			return Snapshot{}, errors.New("empty asset name")
		}
		pos := Position{Asset: b.Asset, Free: b.Free, Locked: b.Locked, Freeze: b.Freeze, Withdrawing: b.Withdrawing, Quantity: format(amount, 24)}
		rate, path, ok := graph.QuoteRate(b.Asset)
		if underlying, earn := graph.EarnUnderlying(b.Asset); earn {
			rate, path, ok = graph.QuoteRate(underlying)
			pos.EarnUnderlying = underlying
			path = append([]string{b.Asset}, path...)
		}
		row := intermediate{Position: pos}
		if ok {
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
		p.Free, p.Locked, p.Freeze, p.Withdrawing, p.Quantity, p.ValueUSDT = "", "", "", "", "", nil
	}
}

// Wallet is one source of balances for a combined portfolio.
type Wallet struct {
	Name     string
	Balances []binance.Balance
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
}

// BuildPortfolio sums each asset across wallets and values it once. Simple
// Earn Flexible balances in the Spot account are counted as their underlying
// asset, in the EarnWallet wallet.
func BuildPortfolio(wallets []Wallet, graph Graph, now time.Time) (Portfolio, error) {
	p := Portfolio{
		GeneratedAt: now.UTC(), QuoteCurrency: quote, PriceSource: priceSource, NotIncluded: NotIncluded,
		WalletsIncluded: []string{}, UnpricedAssets: []string{}, Holdings: []Holding{},
	}
	type accumulator struct {
		total   *big.Rat
		wallets []WalletQuantity
	}
	assets := map[string]*accumulator{}
	earn := false
	for _, w := range wallets {
		p.WalletsIncluded = append(p.WalletsIncluded, w.Name)
		for _, b := range w.Balances {
			amount, err := balanceTotal(b)
			if err != nil {
				return Portfolio{}, fmt.Errorf("%s wallet: %w", w.Name, err)
			}
			if amount.Sign() == 0 {
				continue
			}
			if b.Asset == "" {
				return Portfolio{}, fmt.Errorf("%s wallet: empty asset name", w.Name)
			}
			asset, wallet := b.Asset, w.Name
			if underlying, ok := graph.EarnUnderlying(asset); ok && w.Name == "spot" {
				asset, wallet, earn = underlying, EarnWallet, true
			}
			acc, ok := assets[asset]
			if !ok {
				acc = &accumulator{total: new(big.Rat)}
				assets[asset] = acc
			}
			acc.total.Add(acc.total, amount)
			acc.wallets = append(acc.wallets, WalletQuantity{Wallet: wallet, Quantity: format(amount, 24)})
		}
	}
	if earn {
		p.WalletsIncluded = append(p.WalletsIncluded, EarnWallet)
	}

	type row struct {
		holding Holding
		value   *big.Rat
	}
	rows := []row{}
	total := new(big.Rat)
	for asset, acc := range assets {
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
