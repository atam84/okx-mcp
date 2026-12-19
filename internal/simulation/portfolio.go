// Package simulation replays hypothetical, fully settled Spot movements.
// It has no exchange client, account credentials or market clock.
package simulation

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

const quote = "USDT"

type Scenario struct {
	Initial []Allocation `json:"initial" jsonschema:"one allocation per asset, up to 100, USDT defaults to zero"`
	Events  []Event      `json:"events,omitempty" jsonschema:"ordered hypothetical net movements, up to 1000. Each call starts from initial"`
}

type Allocation struct {
	Asset     string `json:"asset" jsonschema:"asset symbol, e.g. ETH or USDT"`
	Protected string `json:"protected,omitempty" jsonschema:"non-spendable units, default zero"`
	Available string `json:"available,omitempty" jsonschema:"spendable units, default zero"`
	PriceUSDT string `json:"price_usdt,omitempty" jsonschema:"positive final valuation price per unit for both portfolios, required except for USDT at 1"`
}

type Event struct {
	Kind     string `json:"kind" jsonschema:"deposit or withdraw for external flows, buy or sell to open a cycle, close to consume its full reserve"`
	Asset    string `json:"asset" jsonschema:"flow currency or base asset of the Spot USDT cycle"`
	Amount   string `json:"amount" jsonschema:"positive flow or amount spent. USDT for buy, base units for sell, entire reserved amount for close"`
	CycleID  string `json:"cycle_id,omitempty" jsonschema:"unique cycle identifier for buy or sell, same identifier to close"`
	Received string `json:"received,omitempty" jsonschema:"net units received after fees for buy, sell or close in the opposite currency"`
}

type Report struct {
	Balances       []Balance    `json:"balances"`
	OpenCycles     []Reserve    `json:"open_cycles" jsonschema:"locked balances already included in the managed totals"`
	ClosedCycles   []Settlement `json:"closed_cycles"`
	ManagedUSDT    string       `json:"managed_usdt"`
	PassiveUSDT    string       `json:"passive_usdt"`
	DifferenceUSDT string       `json:"difference_usdt" jsonschema:"managed minus passive at the same final prices, including open reserves"`
}

type Balance struct {
	Asset     string `json:"asset"`
	PriceUSDT string `json:"price_usdt"`
	Protected string `json:"protected"`
	Available string `json:"available"`
	Reserved  string `json:"reserved"`
	Residual  string `json:"residual,omitempty" jsonschema:"unspent change from completed exit orders, excluded from available"`
	Gains     string `json:"gains" jsonschema:"positive realized surplus kept outside the available balance"`
	Total     string `json:"total"`
	Passive   string `json:"passive" jsonschema:"initial units plus net external flows only"`
	NetFlow   string `json:"net_flow" jsonschema:"deposits minus withdrawals in this currency"`
}

type Reserve struct {
	CycleID        string `json:"cycle_id"`
	Instrument     string `json:"instrument"`
	PrincipalAsset string `json:"principal_asset"`
	Principal      string `json:"principal"`
	ReservedAsset  string `json:"reserved_asset"`
	Reserved       string `json:"reserved"`
	Recovered      string `json:"recovered,omitempty" jsonschema:"proceeds locked during partial exits, in principal units"`
}

type Settlement struct {
	CycleID    string `json:"cycle_id"`
	Instrument string `json:"instrument"`
	Asset      string `json:"asset" jsonschema:"currency of the result, USDT for buy-first cycles and base units for sell-first cycles"`
	Net        string `json:"net" jsonschema:"received minus principal, signed"`
}

type holding struct {
	price, protected, available, passive *big.Rat
	gains, flow, locked, residual        big.Rat
}

type cycle struct {
	id, base, spentAsset, heldAsset string
	principal, held                 *big.Rat
	recovered                       big.Rat
	closed                          bool
}

type ledger struct {
	assets   []string
	holdings map[string]*holding
	cycles   map[string]*cycle
	opened   []*cycle
	settled  []Settlement
}

var (
	symbol     = regexp.MustCompile(`^[A-Z0-9]{1,30}$`)
	identifier = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	plain      = regexp.MustCompile(`^[0-9]{1,20}(\.[0-9]{1,20})?$`)
)

func number(raw string, optional bool) (*big.Rat, error) {
	if raw == "" && optional {
		return new(big.Rat), nil
	}
	if !plain.MatchString(raw) {
		return nil, fmt.Errorf("expected an unsigned plain decimal with at most 20 digits on each side of the point")
	}
	x, _ := new(big.Rat).SetString(raw)
	if !optional && x.Sign() == 0 {
		return nil, fmt.Errorf("must be positive")
	}
	return x, nil
}

// Base quantities and prices have at most 20 decimal places each.
// Their products are in USDT, which is always valued at one.
func decimal(x *big.Rat) string {
	return strings.TrimRight(strings.TrimRight(x.FloatString(40), "0"), ".")
}

// Replay returns no partial report if any movement is invalid. Sequence
// within the supplied list defines the shared clock for external flows.
func Replay(in Scenario) (Report, error) {
	if len(in.Initial) == 0 || len(in.Initial) > 100 || len(in.Events) > 1000 {
		return Report{}, fmt.Errorf("expected 1 to 100 initial balances and at most 1000 events")
	}
	l, err := newLedger(in.Initial)
	if err != nil {
		return Report{}, err
	}
	for i, e := range in.Events {
		if err := l.apply(e); err != nil {
			return Report{}, fmt.Errorf("events[%d]: %w", i, err)
		}
	}
	return l.report(), nil
}

func newLedger(initial []Allocation) (*ledger, error) {
	l := ledger{holdings: make(map[string]*holding), cycles: make(map[string]*cycle), settled: []Settlement{}}
	for i, a := range initial {
		if err := l.allocate(a); err != nil {
			return nil, fmt.Errorf("initial[%d]: %w", i, err)
		}
	}
	if l.holdings[quote] == nil {
		if err := l.allocate(Allocation{Asset: quote}); err != nil {
			return nil, err
		}
	}
	return &l, nil
}

func (l *ledger) allocate(a Allocation) error {
	asset := strings.ToUpper(strings.TrimSpace(a.Asset))
	if !symbol.MatchString(asset) || l.holdings[asset] != nil {
		return fmt.Errorf("asset must be a unique currency symbol")
	}
	if asset == quote && a.PriceUSDT == "" {
		a.PriceUSDT = "1"
	}
	price, err := number(a.PriceUSDT, false)
	if err != nil {
		return fmt.Errorf("price_usdt: %w", err)
	}
	if asset == quote && price.Cmp(big.NewRat(1, 1)) != 0 {
		return fmt.Errorf("USDT price_usdt must be 1")
	}
	protected, err := number(a.Protected, true)
	if err != nil {
		return fmt.Errorf("protected: %w", err)
	}
	free, err := number(a.Available, true)
	if err != nil {
		return fmt.Errorf("available: %w", err)
	}
	l.assets = append(l.assets, asset)
	l.holdings[asset] = &holding{price: price, protected: protected, available: free, passive: new(big.Rat).Add(protected, free)}
	return nil
}

func (l *ledger) apply(e Event) error {
	asset := strings.ToUpper(strings.TrimSpace(e.Asset))
	h := l.holdings[asset]
	if h == nil {
		return fmt.Errorf("asset must be declared in initial or be USDT")
	}
	amount, err := number(e.Amount, false)
	if err != nil {
		return fmt.Errorf("amount: %w", err)
	}
	switch e.Kind {
	case "deposit", "withdraw":
		if e.CycleID != "" || e.Received != "" {
			return fmt.Errorf("external flows cannot have cycle_id or received")
		}
		if e.Kind == "withdraw" {
			if amount.Cmp(h.available) > 0 || amount.Cmp(h.passive) > 0 {
				return fmt.Errorf("withdrawal exceeds available or passive balance of %s", asset)
			}
			amount.Neg(amount)
		}
		h.available.Add(h.available, amount)
		h.passive.Add(h.passive, amount)
		h.flow.Add(&h.flow, amount)
		return nil
	case "buy", "sell", "close":
	default:
		return fmt.Errorf("kind must be deposit, withdraw, buy, sell or close")
	}
	if asset == quote || !identifier.MatchString(e.CycleID) {
		return fmt.Errorf("cycle requires a non-USDT base asset and a cycle_id of 1 to 64 letters, digits, dots, underscores or hyphens")
	}
	received, err := number(e.Received, false)
	if err != nil {
		return fmt.Errorf("received: %w", err)
	}
	if e.Kind == "close" {
		return l.close(e.CycleID, asset, amount, received)
	}
	if l.cycles[e.CycleID] != nil {
		return fmt.Errorf("cycle_id already used")
	}
	spent, held := asset, quote
	if e.Kind == "buy" {
		spent, held = quote, asset
	}
	free := l.holdings[spent].available
	if free.Cmp(amount) < 0 {
		return fmt.Errorf("insufficient available %s", spent)
	}
	free.Sub(free, amount)
	// The receipt exists only in this cycle. It never enters the free pool.
	c := &cycle{id: e.CycleID, base: asset, spentAsset: spent, heldAsset: held, principal: amount, held: received}
	l.cycles[c.id] = c
	l.opened = append(l.opened, c)
	return nil
}

func (l *ledger) close(id, asset string, amount, received *big.Rat) error {
	c := l.cycles[id]
	if c == nil || c.closed || c.base != asset {
		return fmt.Errorf("cycle_id must identify an open cycle for this asset")
	}
	if c.held.Cmp(amount) != 0 {
		return fmt.Errorf("amount must match the entire %s reserve for this cycle", c.heldAsset)
	}
	l.settle(c, received)
	return nil
}

func (l *ledger) settle(c *cycle, received *big.Rat) {
	h := l.holdings[c.spentAsset]
	net := new(big.Rat).Sub(received, c.principal)
	if net.Sign() > 0 {
		h.gains.Add(&h.gains, net)
		h.available.Add(h.available, c.principal)
	} else {
		h.available.Add(h.available, received)
	}
	c.closed = true
	l.settled = append(l.settled, Settlement{CycleID: c.id, Instrument: c.base + "-USDT", Asset: c.spentAsset, Net: decimal(net)})
}

func (l *ledger) reservations() map[string]*big.Rat {
	reserved := make(map[string]*big.Rat)
	for _, asset := range l.assets {
		reserved[asset] = new(big.Rat).Set(&l.holdings[asset].locked)
	}
	for _, c := range l.opened {
		if c.closed {
			continue
		}
		r := reserved[c.heldAsset]
		r.Add(r, c.held)
		reserved[c.spentAsset].Add(reserved[c.spentAsset], &c.recovered)
	}
	return reserved
}

func (h *holding) total(reserved *big.Rat) *big.Rat {
	total := new(big.Rat).Add(h.protected, h.available)
	total.Add(total, reserved)
	total.Add(total, &h.gains)
	return total.Add(total, &h.residual)
}

func (l *ledger) report() Report {
	out := Report{OpenCycles: []Reserve{}, ClosedCycles: l.settled}
	reserved := l.reservations()
	for _, c := range l.opened {
		if c.closed {
			continue
		}
		out.OpenCycles = append(out.OpenCycles, Reserve{CycleID: c.id, Instrument: c.base + "-USDT", PrincipalAsset: c.spentAsset,
			Principal: decimal(c.principal), ReservedAsset: c.heldAsset, Reserved: decimal(c.held), Recovered: nonzero(&c.recovered)})
	}
	var managed, passive big.Rat
	for _, asset := range l.assets {
		h, r := l.holdings[asset], reserved[asset]
		total := h.total(r)
		managed.Add(&managed, new(big.Rat).Mul(total, h.price))
		passive.Add(&passive, new(big.Rat).Mul(h.passive, h.price))
		out.Balances = append(out.Balances, Balance{Asset: asset, PriceUSDT: decimal(h.price), Protected: decimal(h.protected),
			Available: decimal(h.available), Reserved: decimal(r), Residual: nonzero(&h.residual), Gains: decimal(&h.gains), Total: decimal(total), Passive: decimal(h.passive), NetFlow: decimal(&h.flow)})
	}
	out.ManagedUSDT = decimal(&managed)
	out.PassiveUSDT = decimal(&passive)
	out.DifferenceUSDT = decimal(new(big.Rat).Sub(&managed, &passive))
	return out
}

func nonzero(n *big.Rat) string {
	if n.Sign() == 0 {
		return ""
	}
	return decimal(n)
}
