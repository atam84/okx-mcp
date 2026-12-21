// Command range-scanner ranks Spot USDT pairs for range trading: how often
// they swing, whether a trend works against them, how a grid or a sell-first
// ladder would have done, and whether the book, the news or a token unlock
// rules them out. The core supplies the market data.
package main

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "range-scanner"

type input struct {
	// Reserved fields, read by the core to collect the data.
	Instruments []string `json:"instruments,omitempty"`
	Top         *int     `json:"top,omitempty"`
	Days        *int     `json:"days,omitempty"`
	AsOf        string   `json:"as_of,omitempty"`
	Offline     bool     `json:"offline,omitempty"`

	Steps            []float64           `json:"steps,omitempty"`
	Span             *float64            `json:"span,omitempty"`
	CapitalUSDT      *float64            `json:"capital_usdt,omitempty"`
	FeeRate          *float64            `json:"fee_rate,omitempty"`
	Mode             string              `json:"mode,omitempty"`
	SizeUSDT         *float64            `json:"size_usdt,omitempty"`
	MinVolumeUSDT    *float64            `json:"min_volume_usdt,omitempty"`
	MaxSpreadBps     *float64            `json:"max_spread_bps,omitempty"`
	MinLevelRatio    *float64            `json:"min_level_ratio,omitempty"`
	MaxDeclinePct    *float64            `json:"max_decline_pct,omitempty"`
	MaxEfficiency    *float64            `json:"max_efficiency_ratio,omitempty"`
	MinRoundTripsDay *float64            `json:"min_round_trips_per_day,omitempty"`
	Exclude          []string            `json:"exclude,omitempty"`
	ExtraAssets      map[string][]string `json:"extra_assets,omitempty"`
	RiskNewsDays     *int                `json:"risk_news_days,omitempty"`
	UnlockDays       *int                `json:"unlock_days,omitempty"`
	MaxUnlockPct     *float64            `json:"max_unlock_pct,omitempty"`
	Tiers            *int                `json:"tiers,omitempty"`
}

type settings struct {
	steps                                                    []float64
	span, capital, fee, size, minVolume, maxSpread, minLevel float64
	maxDecline, maxER, minTrips, maxUnlock                   float64
	mode                                                     string
	exclude                                                  []string
	newsDays, unlockDays, tiers                              int
	extra                                                    map[string][]string
}

func or[T any](p *T, v T) T {
	if p == nil {
		return v
	}
	return *p
}

func configure(in input) (settings, error) {
	s := settings{
		steps: in.Steps, span: or(in.Span, 0.35), capital: or(in.CapitalUSDT, 100), fee: or(in.FeeRate, 0.0008),
		size: or(in.SizeUSDT, 50), minVolume: or(in.MinVolumeUSDT, 3_000_000), maxSpread: or(in.MaxSpreadBps, 20), minLevel: or(in.MinLevelRatio, 1),
		maxDecline: or(in.MaxDeclinePct, 20), maxER: or(in.MaxEfficiency, 0.05), minTrips: or(in.MinRoundTripsDay, 1), maxUnlock: or(in.MaxUnlockPct, 1),
		mode: cmp.Or(in.Mode, "both"), exclude: in.Exclude, newsDays: or(in.RiskNewsDays, 14), unlockDays: or(in.UnlockDays, 14), tiers: or(in.Tiers, 4), extra: in.ExtraAssets,
	}
	if s.steps == nil {
		s.steps = []float64{0.02, 0.03, 0.05}
	}
	if in.Exclude == nil {
		s.exclude = slices.Clone(categoryNames)
	}
	if len(s.steps) == 0 || len(s.steps) > 6 {
		return s, plugin.Invalid("one_to_six_steps", "steps")
	}
	for i, st := range s.steps {
		if !(st >= 0.005 && st <= 0.5) {
			return s, plugin.Invalid("step_out_of_range", "steps[%d]", i)
		}
	}
	checks := []struct {
		name      string
		v, lo, hi float64
	}{{"span", s.span, 0.05, 1}, {"capital_usdt", s.capital, 1, 1e9}, {"fee_rate", s.fee, 0, 0.01}, {"size_usdt", s.size, 0.01, 1e9},
		{"min_volume_usdt", s.minVolume, 0, 1e13}, {"max_spread_bps", s.maxSpread, 0, 10000}, {"min_level_ratio", s.minLevel, 0, 1000},
		{"max_decline_pct", s.maxDecline, 0, 100}, {"max_efficiency_ratio", s.maxER, 0, 1}, {"min_round_trips_per_day", s.minTrips, 0, 100},
		{"max_unlock_pct", s.maxUnlock, 0, 100}}
	for _, c := range checks {
		if !(c.v >= c.lo && c.v <= c.hi) {
			return s, plugin.Invalid("out_of_range", "%s", c.name)
		}
	}
	if s.mode != "both" && s.mode != "sell_first" && s.mode != "usdt_start" {
		return s, plugin.Invalid("unknown_mode", "mode")
	}
	if s.newsDays < 1 || s.newsDays > 30 {
		return s, plugin.Invalid("out_of_range", "risk_news_days")
	}
	if s.tiers < 1 || s.tiers > 20 {
		return s, plugin.Invalid("out_of_range", "tiers")
	}
	if s.unlockDays < 1 || s.unlockDays > 30 {
		return s, plugin.Invalid("out_of_range", "unlock_days")
	}
	for i, c := range s.exclude {
		if !slices.Contains(categoryNames, c) {
			return s, plugin.Invalid("unknown_category", "exclude[%d]", i)
		}
	}
	for c := range s.extra {
		if !slices.Contains(categoryNames, c) || c == "tokenized_stocks" {
			return s, plugin.Invalid("unknown_category", "extra_assets")
		}
	}
	return s, nil
}

type liquidity struct {
	Volume24hUSDT float64 `json:"volume_24h_usdt"`
	SpreadBps     float64 `json:"spread_bps"`
	LevelUSDT     float64 `json:"level_usdt"`
	LevelRatio    float64 `json:"level_ratio"`
}

type riskNews struct {
	Published time.Time `json:"published"`
	Category  string    `json:"category"`
	Uncertain bool      `json:"uncertain"`
	Source    string    `json:"source"`
	Title     string    `json:"title"`
}

type unlock struct {
	Time           time.Time `json:"time"`
	Quantity       *float64  `json:"quantity,omitempty"`
	PctCirculating *float64  `json:"pct_circulating,omitempty"`
	Source         string    `json:"source"`
	Conflict       bool      `json:"conflict"`
}

type result struct {
	Instrument string   `json:"instrument"`
	Category   string   `json:"category"`
	Passed     bool     `json:"passed"`
	Reasons    []string `json:"reasons"`
	Score      float64  `json:"score"`
	measures
	RoundTripsPerDay []float64  `json:"round_trips_per_day"`
	Grids            []Grid     `json:"grids,omitempty"`
	Ladders          []Ladder   `json:"ladders,omitempty"`
	Liquidity        *liquidity `json:"liquidity"`
	RiskNews         []riskNews `json:"risk_news"`
	Unlocks          []unlock   `json:"unlocks"`
}

type skipped struct {
	Instrument string `json:"instrument"`
	Reason     string `json:"reason"`
}

type output struct {
	AsOf           string    `json:"as_of"`
	Days           int       `json:"days"`
	Steps          []float64 `json:"steps"`
	Mode           string    `json:"mode"`
	SizeUSDT       float64   `json:"size_usdt"`
	Evaluated      int       `json:"evaluated"`
	Passed         int       `json:"passed"`
	NewsChecked    bool      `json:"news_checked"`
	UnlocksChecked bool      `json:"unlocks_checked"`
	Results        []result  `json:"results"`
	Skipped        []skipped `json:"skipped"`
	Notes          []string  `json:"notes"`
}

var riskCategories = []string{"SECURITY", "DELISTING", "NETWORK_OUTAGE", "NETWORK_INCIDENT"}

const (
	// minHours is grid_scan.py's minimum history: 30 days of hourly candles.
	minHours = 24 * 30
	// These bound what is listed per instrument, so that 100 instruments
	// stay well under 1 MiB.
	maxNews, maxTitle, maxListed = 3, 120, 5
)

func analyze(in input, m plugin.Market) (output, error) {
	if m.AsOf.IsZero() {
		return output{}, errors.New("market data without a decision time")
	}
	s, err := configure(in)
	if err != nil {
		return output{}, err
	}
	out := output{AsOf: m.AsOf.UTC().Format(time.RFC3339), Days: m.Days, Steps: s.steps, Mode: s.mode, SizeUSDT: s.size,
		NewsChecked: m.NewsChecked, UnlocksChecked: m.UnlocksChecked, Results: []result{}, Skipped: []skipped{}, Notes: slices.Clone(m.Notes)}
	if out.Notes == nil {
		out.Notes = []string{}
	}
	for _, u := range m.Unavailable {
		out.Skipped = append(out.Skipped, skipped{u.Instrument, u.Reason})
	}
	if !m.NewsChecked {
		out.Notes = append(out.Notes, "risk news were not checked")
	}
	if !m.UnlocksChecked {
		out.Notes = append(out.Notes, "token unlocks were not checked: an empty unlock list proves nothing")
	}
	for _, row := range m.Instruments {
		cs := row.Candles["1h"].Bars
		if len(cs) < minHours {
			out.Skipped = append(out.Skipped, skipped{row.Instrument, "insufficient_history"})
			continue
		}
		if slices.ContainsFunc(cs, func(b plugin.Bar) bool { return !(b.Open > 0 && b.High > 0 && b.Low > 0 && b.Close > 0) }) {
			out.Skipped = append(out.Skipped, skipped{row.Instrument, "invalid_candles"})
			continue
		}
		r := evaluate(s, row, cs, m.AsOf)
		out.Results = append(out.Results, r)
	}
	slices.SortStableFunc(out.Results, func(a, b result) int {
		if a.Passed != b.Passed {
			if a.Passed {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.Score, a.Score), strings.Compare(a.Instrument, b.Instrument))
	})
	out.Evaluated = len(out.Results)
	for _, r := range out.Results {
		if r.Passed {
			out.Passed++
		}
	}
	return out, nil
}

func evaluate(s settings, row plugin.MarketInstrument, cs []plugin.Bar, asOf time.Time) result {
	r := result{Instrument: row.Instrument, Category: category(s, row), Reasons: []string{}, measures: measure(cs), RiskNews: []riskNews{}, Unlocks: []unlock{}}
	r.VsSMA7Pct, r.VsSMA50Pct = smaGap(row.Candles["1d"].Bars, r.Last, 7), smaGap(row.Candles["1d"].Bars, r.Last, 50)
	days := float64(len(cs)) / 24
	for _, st := range s.steps {
		g := grid(cs, st, s.span, s.capital, s.fee)
		r.RoundTripsPerDay = append(r.RoundTripsPerDay, float64(g.Sells)/days)
		if s.mode != "sell_first" {
			r.Grids = append(r.Grids, g)
		}
		if s.mode != "usdt_start" {
			r.Ladders = append(r.Ladders, ladder(cs, st, s.tiers, s.capital, s.fee))
		}
	}
	// grid_scan.py ranks by the realized spread of the grid with the best
	// final value; sell_first alone ranks by the best ladder.
	if len(r.Grids) > 0 {
		best := slices.MaxFunc(r.Grids, func(a, b Grid) int { return cmp.Compare(a.FinalValue, b.FinalValue) })
		r.Score = best.RealizedUSDT
	} else {
		best := slices.MaxFunc(r.Ladders, func(a, b Ladder) int { return cmp.Compare(a.FinalValue, b.FinalValue) })
		r.Score = best.RealizedUSDT
	}
	reject := func(reason string) { r.Reasons = append(r.Reasons, reason) }
	if r.Category != "" && slices.Contains(s.exclude, r.Category) {
		reject("excluded_category")
	}
	if row.State != "" && row.State != "live" {
		reject("not_live")
	}
	if r.ChangePct < -s.maxDecline {
		reject("downtrend")
	}
	if r.EfficiencyRatio > s.maxER {
		reject("trending")
	}
	if r.RoundTripsPerDay[0] < s.minTrips {
		reject("few_round_trips")
	}
	if t := row.Ticker; t == nil {
		reject("no_ticker")
	} else {
		// The same measure as scan_spot_liquidity: the smaller side of the
		// best bid and ask, in USDT, against the order size.
		l := &liquidity{Volume24hUSDT: t.Volume24hUSDT}
		r.Liquidity = l
		book := t.Bid > 0 && t.Ask > t.Bid
		if book {
			l.SpreadBps = (t.Ask - t.Bid) / ((t.Ask + t.Bid) / 2) * 10000
			l.LevelUSDT = math.Min(t.Bid*t.BidSize, t.Ask*t.AskSize)
			l.LevelRatio = l.LevelUSDT / s.size
		} else {
			reject("invalid_book")
		}
		if l.Volume24hUSDT < s.minVolume {
			reject("low_volume")
		}
		if book && l.SpreadBps > s.maxSpread {
			reject("wide_spread")
		}
		if book && l.LevelRatio < s.minLevel {
			reject("insufficient_depth")
		}
	}
	for _, n := range row.News {
		if slices.Contains(riskCategories, n.Category) && !n.Published.Before(asOf.AddDate(0, 0, -s.newsDays)) && len(r.RiskNews) < maxNews {
			r.RiskNews = append(r.RiskNews, riskNews{n.Published, n.Category, n.Uncertain, n.Source, clip(n.Title, maxTitle)})
		}
	}
	if len(r.RiskNews) > 0 {
		reject("risk_news")
	}
	conflict, unknown, large := false, false, false
	for _, u := range row.Unlocks {
		if u.Time.Before(asOf.AddDate(0, 0, -1)) || u.Time.After(asOf.AddDate(0, 0, s.unlockDays)) {
			continue
		}
		if len(r.Unlocks) < maxListed {
			r.Unlocks = append(r.Unlocks, unlock{u.Time, u.Quantity, u.PctCirculating, u.Source, u.Conflict})
		}
		conflict = conflict || u.Conflict
		switch {
		case u.PctCirculating == nil:
			unknown = true
		case *u.PctCirculating >= s.maxUnlock:
			large = true
		}
	}
	switch {
	case large:
		reject("token_unlock")
	case conflict:
		reject("token_unlock_conflict")
	case unknown:
		reject("token_unlock_unknown_size")
	}
	r.Passed = len(r.Reasons) == 0
	return r
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func smaGap(days []plugin.Bar, last float64, n int) *float64 {
	if len(days) < n {
		return nil
	}
	sum := 0.0
	for _, d := range days[len(days)-n:] {
		sum += d.Close
	}
	if !(sum > 0) {
		return nil
	}
	gap := (last/(sum/float64(n)) - 1) * 100
	return &gap
}

func main() { plugin.MainMarket(id, analyze) }
