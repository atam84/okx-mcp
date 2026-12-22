package journal

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

// DefaultBudget is the budget of the strategies without a budget of their
// own, untagged orders included unless "untagged" has one (PL-14).
const DefaultBudget = "default"

const (
	maxBudgets    = 100
	maxBudgetFile = 64 << 10
	newBuyWindow  = 24 * time.Hour
)

var budgetKey = regexp.MustCompile(`^[A-Za-z0-9_.]{1,48}$`)

// Budget limits the Spot buys of one strategy. A new buy is a buy that
// does not close a sale; a follow-up buy names the sale it closes.
type Budget struct {
	AllowNewBuys      *bool  `json:"allow_new_buys,omitempty"`
	AllowFollowUpBuys *bool  `json:"allow_follow_up_buys,omitempty"`
	MaxOpenUSDT       string `json:"max_open_usdt,omitempty"`
	MaxNewUSDTPerDay  string `json:"max_new_usdt_per_day,omitempty"`
	maxOpen, maxNew   *big.Rat
}

func (b Budget) newBuys() bool      { return b.AllowNewBuys == nil || *b.AllowNewBuys }
func (b Budget) followUpBuys() bool { return b.AllowFollowUpBuys == nil || *b.AllowFollowUpBuys }

// Budgets are the user's budgets by strategy, the tag prefix before its
// first '-' (lower case here), and the default.
type Budgets struct {
	byStrategy map[string]Budget
	names      map[string]string // lower case -> as written, without the trailing '-'
}

// LoadBudgets reads and checks a budgets file.
func LoadBudgets(path string) (Budgets, error) {
	f, err := os.Open(path)
	if err != nil {
		return Budgets{}, fmt.Errorf("budgets file: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBudgetFile+1))
	if err != nil {
		return Budgets{}, fmt.Errorf("budgets file: %w", err)
	}
	if len(data) > maxBudgetFile {
		return Budgets{}, errors.New("budgets file: larger than 64 KiB")
	}
	b, err := ParseBudgets(data)
	if err != nil {
		return Budgets{}, fmt.Errorf("budgets file: %w", err)
	}
	return b, nil
}

// ParseBudgets reads budgets such as {"T-": {"allow_new_buys": false},
// "G-": {"max_open_usdt": "100"}, "default": {...}}.
func ParseBudgets(data []byte) (Budgets, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return Budgets{}, errors.New("expected a JSON object of budgets by strategy")
	}
	if len(raw) > maxBudgets {
		return Budgets{}, fmt.Errorf("at most %d budgets", maxBudgets)
	}
	out := Budgets{byStrategy: map[string]Budget{}, names: map[string]string{}}
	for key, body := range raw {
		name := strings.TrimSuffix(strings.TrimSpace(key), "-")
		if !budgetKey.MatchString(name) {
			return Budgets{}, fmt.Errorf("budget %q: the key is a strategy, the tag prefix before its first '-' (such as T- or G-), or default", key)
		}
		lower := strings.ToLower(name)
		if _, dup := out.byStrategy[lower]; dup {
			return Budgets{}, fmt.Errorf("budget %q is given twice", key)
		}
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.DisallowUnknownFields()
		var b Budget
		if err := dec.Decode(&b); err != nil {
			return Budgets{}, fmt.Errorf("budget %q: %v", key, err)
		}
		for _, f := range []struct {
			name, text string
			out        **big.Rat
		}{{"max_open_usdt", b.MaxOpenUSDT, &b.maxOpen}, {"max_new_usdt_per_day", b.MaxNewUSDTPerDay, &b.maxNew}} {
			if f.text == "" {
				continue
			}
			v, ok := new(big.Rat).SetString(f.text)
			if !ok || v.Sign() < 0 || strings.ContainsAny(f.text, "eE/") || len(f.text) > 24 {
				return Budgets{}, fmt.Errorf("budget %q: %s must be a decimal string of USDT, 0 or more", key, f.name)
			}
			*f.out = v
		}
		out.byStrategy[lower], out.names[lower] = b, name
	}
	return out, nil
}

// Empty reports whether no budget is set.
func (b Budgets) Empty() bool { return len(b.byStrategy) == 0 }

// key returns the budget that applies to a strategy, if any.
func (b Budgets) key(strategy string) (string, bool) {
	s := strings.ToLower(strategy)
	if _, ok := b.byStrategy[s]; ok {
		return s, true
	}
	if _, ok := b.byStrategy[DefaultBudget]; ok {
		return DefaultBudget, true
	}
	return "", false
}

// Use is what the strategies of one budget have in use, in USDT.
type Use struct {
	Open    *big.Rat // inventory at cost, open new buys and pending new trigger buys
	New24h  *big.Rat // new buys placed in the last 24 hours
	members map[string]bool
}

// BudgetUse sums, by budget, the USDT-quoted Spot exposure of the journal:
// the inventory at average cost (as get_strategy_pnl reports it), the
// unfilled part of open buys that close no sale and the pending trigger buys
// that close no sale, plus the new buys placed in the last 24 hours (open
// ones at their full size, others at what filled).
func (b Budgets) BudgetUse(entries []Entry, fills []datastore.JournalFill, labels map[string]datastore.Label, now time.Time) map[string]*Use {
	out := map[string]*Use{}
	add := func(strategy string, open, recent *big.Rat) {
		key, ok := b.key(strategy)
		if !ok {
			return
		}
		u := out[key]
		if u == nil {
			u = &Use{Open: new(big.Rat), New24h: new(big.Rat), members: map[string]bool{}}
			out[key] = u
		}
		u.members[strategy] = true
		if open != nil {
			u.Open.Add(u.Open, open)
		}
		if recent != nil {
			u.New24h.Add(u.New24h, recent)
		}
	}
	for _, r := range StrategyPnL(entries, fills, labels, PnLOptions{}) {
		add(r.Strategy, nil, nil)
		for _, h := range r.Open.Inventory {
			if _, quote := pair(h.Instrument); quote == "USDT" {
				add(r.Strategy, rat(h.Cost), nil)
			}
		}
	}
	since := now.Add(-newBuyWindow).UnixMilli()
	for _, e := range entries {
		if e.InstType != okx.InstSpot || e.Side != "buy" || e.ClosesSale != "" {
			continue
		}
		if _, quote := pair(e.Instrument); quote != "USDT" {
			continue
		}
		var open, recent *big.Rat
		if IsOpen(e.State) {
			open = entryValue(e, e.Kind == "order")
			if e.CreatedMS >= since {
				recent = entryValue(e, false)
			}
		} else if e.Kind == "order" && e.CreatedMS >= since {
			price := rat(e.AvgPrice)
			if price.Sign() == 0 {
				price = rat(e.Price)
			}
			recent = new(big.Rat).Mul(rat(e.Filled), price)
		}
		add(e.Strategy, open, recent)
	}
	return out
}

// entryValue values an open buy in USDT: the quote size, or the size at the
// order price (the trigger price for a market trigger); unfilled only
// leaves out what already filled.
func entryValue(e Entry, unfilledOnly bool) *big.Rat {
	size := rat(e.Size)
	if e.SizeUnit == "quote" {
		return size
	}
	if unfilledOnly {
		size.Sub(size, rat(e.Filled))
		if size.Sign() < 0 {
			return new(big.Rat)
		}
	}
	price := rat(e.Price)
	if price.Sign() == 0 {
		price = rat(e.TriggerPrice)
	}
	return size.Mul(size, price)
}

// Buy is one Spot buy to check.
type Buy struct {
	Strategy  string
	FollowUp  bool     // closes a sale
	ValueUSDT *big.Rat // the added exposure; nil or 0 when it adds none
}

// Check refuses the first buy that a budget does not allow. Buys are added
// to the use in order, so a batch is checked as a whole. Errors start with
// "strategy budget"; hide leaves the amounts out.
func (b Budgets) Check(use map[string]*Use, buys []Buy, hide bool) error {
	for _, buy := range buys {
		key, ok := b.key(buy.Strategy)
		if !ok {
			continue
		}
		budget, name := b.byStrategy[key], b.names[key]
		if buy.FollowUp {
			if !budget.followUpBuys() {
				return fmt.Errorf("strategy budget %s refuses buys that close a sale (allow_follow_up_buys is false)", name)
			}
			continue
		}
		if !budget.newBuys() {
			return fmt.Errorf("strategy budget %s refuses new buys (allow_new_buys is false); only a buy that closes a sale of the strategy, named in closes, is allowed", name)
		}
		value := buy.ValueUSDT
		if value == nil || value.Sign() < 0 {
			value = new(big.Rat)
		}
		u := use[key]
		if u == nil {
			u = &Use{Open: new(big.Rat), New24h: new(big.Rat), members: map[string]bool{}}
			use[key] = u
		}
		for _, limit := range []struct {
			max, used *big.Rat
			field     string
			what      string
		}{{budget.maxOpen, u.Open, "max_open_usdt", "open"}, {budget.maxNew, u.New24h, "max_new_usdt_per_day", "of new buys in the last 24 hours"}} {
			if limit.max == nil {
				continue
			}
			if total := new(big.Rat).Add(limit.used, value); total.Cmp(limit.max) > 0 {
				if hide {
					return fmt.Errorf("strategy budget %s: this buy would exceed its %s", name, limit.field)
				}
				return fmt.Errorf("strategy budget %s: %s USDT %s plus this buy's %s exceeds %s %s", name,
					usdt(limit.used), limit.what, usdt(value), limit.field, usdt(limit.max))
			}
		}
		u.Open.Add(u.Open, value)
		u.New24h.Add(u.New24h, value)
	}
	return nil
}

func usdt(v *big.Rat) string { return portfolio.FormatDecimal(v, 2) }

// BudgetView shows one budget and its use.
type BudgetView struct {
	Budget            string   `json:"budget" jsonschema:"strategy (tag prefix before its first '-') or default"`
	Strategies        []string `json:"strategies,omitempty" jsonschema:"strategies of the journal under this budget"`
	AllowNewBuys      bool     `json:"allow_new_buys"`
	AllowFollowUpBuys bool     `json:"allow_follow_up_buys"`
	MaxOpenUSDT       string   `json:"max_open_usdt,omitempty"`
	OpenUSDT          string   `json:"open_usdt,omitempty" jsonschema:"inventory at cost, open new buys and pending new trigger buys, USDT pairs"`
	MaxNewUSDTPerDay  string   `json:"max_new_usdt_per_day,omitempty"`
	NewUSDT24h        string   `json:"new_usdt_24h,omitempty" jsonschema:"new buys placed in the last 24 hours"`
}

// Views lists every budget with its use, in name order, default last.
func (b Budgets) Views(use map[string]*Use, hide bool) []BudgetView {
	keys := make([]string, 0, len(b.byStrategy))
	for k := range b.byStrategy {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if (keys[i] == DefaultBudget) != (keys[j] == DefaultBudget) {
			return keys[j] == DefaultBudget
		}
		return keys[i] < keys[j]
	})
	out := make([]BudgetView, 0, len(keys))
	for _, k := range keys {
		budget := b.byStrategy[k]
		v := BudgetView{Budget: b.names[k], AllowNewBuys: budget.newBuys(), AllowFollowUpBuys: budget.followUpBuys()}
		u := use[k]
		if u != nil {
			for m := range u.members {
				v.Strategies = append(v.Strategies, m)
			}
			sort.Strings(v.Strategies)
		}
		if !hide {
			open, recent := new(big.Rat), new(big.Rat)
			if u != nil {
				open, recent = u.Open, u.New24h
			}
			if budget.maxOpen != nil {
				v.MaxOpenUSDT, v.OpenUSDT = usdt(budget.maxOpen), usdt(open)
			}
			if budget.maxNew != nil {
				v.MaxNewUSDTPerDay, v.NewUSDT24h = usdt(budget.maxNew), usdt(recent)
			}
		}
		out = append(out, v)
	}
	return out
}
