// Command drawdown-circuit-breaker evaluates offline loss rules in UTC.
package main

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/atam84/okx-mcp/sdk/go"
)

const id = "drawdown-circuit-breaker"

type input struct {
	Theses  []object `json:"theses"`
	Capital float64  `json:"account_size"`
	AsOf    string   `json:"as_of"`
	Config  any      `json:"config,omitempty"`
}

func settings(raw any) (map[string]float64, error) {
	c := map[string]float64{"max_daily_loss_pct": 2, "weekly_drawdown_pct": 5, "monthly_drawdown_pct": 8, "losing_streak_n": 2, "cooldown_hours": 24}
	if raw == nil {
		return c, nil
	}
	fields, ok := raw.(object)
	if !ok {
		return nil, plugin.Invalid("object_required", "config")
	}
	for key, value := range fields {
		if c[key] == 0 {
			return nil, plugin.Invalid("unknown_setting", "config")
		}
		n, ok := number(value)
		if !ok || n <= 0 || key == "losing_streak_n" && math.Trunc(n) != n {
			return nil, plugin.Invalid("positive_number", "config.%s", key)
		}
		c[key] = n
	}
	return c, nil
}

type rule struct {
	Name      string `json:"rule"`
	Threshold any    `json:"threshold"`
	Observed  any    `json:"observed"`
	Until     any    `json:"active_until"`
	Detail    string `json:"detail"`
}

// streak counts the most recent losing closes. Closes with the same timestamp
// have no known order, so losses are placed after gains and the count errs
// toward pausing. Otherwise the input order is kept.
func streak(closes []event) (int, time.Time) {
	sort.SliceStable(closes, func(i, j int) bool {
		if closes[i].at.Equal(closes[j].at) {
			return closes[i].pnl >= 0 && closes[j].pnl < 0
		}
		return closes[i].at.Before(closes[j].at)
	})
	count := 0
	for i := len(closes) - 1; i >= 0 && closes[i].pnl < 0; i-- {
		count++
	}
	if count == 0 {
		return 0, time.Time{}
	}
	return count, closes[len(closes)-1].at
}

func analyze(in input) (object, error) {
	asOf, ok := timestamp(in.AsOf, true)
	switch {
	case !ok:
		return nil, plugin.Invalid("date_required", "as_of")
	case in.Capital <= 0:
		return nil, plugin.Invalid("positive_number", "account_size")
	case in.Theses == nil:
		return nil, plugin.Invalid("required", "theses")
	}
	cfg, err := settings(in.Config)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var l ledger
	for i, t := range in.Theses {
		if err := validate(i, t, seen); err != nil {
			return nil, err
		}
		l.collect(t, asOf)
	}
	warnings := append([]string{}, l.warnings...)
	warnings = append(warnings, l.terminalWarnings...)
	day := asOf.Truncate(24 * time.Hour)
	week := day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
	month := day.AddDate(0, 0, 1-day.Day())
	count, last := streak(l.closes)
	var lastISO any
	if count > 0 {
		lastISO = iso(last)
	}
	metrics := object{"theses_scanned": len(in.Theses), "consecutive_losses": count, "last_loss_exit_at": lastISO}
	rules := []rule{}
	rec := "TRADING_ALLOWED"
	rationale := "No account-level circuit breaker rules are active; new trade risk may proceed."
	for i, p := range []struct {
		start, end                                  time.Time
		label, metric, config, name, prefix, period string
	}{
		{day, day.AddDate(0, 0, 1), "today", "today", "max_daily_loss_pct", "max_daily_loss", "Realized P&L today", "daily"},
		{week, week.AddDate(0, 0, 7), "week-to-date", "wtd", "weekly_drawdown_pct", "weekly_drawdown_halt", "Week-to-date realized P&L", "weekly"},
		{month, month.AddDate(0, 1, 0), "month-to-date", "mtd", "monthly_drawdown_pct", "monthly_drawdown_halt", "Month-to-date realized P&L", "monthly"},
	} {
		total := new(big.Rat)
		for _, e := range l.entries {
			if !e.at.Before(p.start) {
				total.Add(total, exact(e.pnl))
			}
		}
		if math.IsInf(decimal(total), 0) {
			warnings = append(warnings, "Could not aggregate realized_pnl for "+p.label+": aggregate is non-finite")
			total.SetInt64(0)
		}
		metrics["realized_pnl_"+p.metric] = decimal(total)
		limit := new(big.Rat).Mul(exact(in.Capital), exact(cfg[p.config]))
		limit.Quo(limit, big.NewRat(100, 1))
		if decimal(limit) <= 0 || math.IsInf(decimal(limit), 0) {
			return nil, errors.New("invalid threshold")
		}
		if new(big.Rat).Neg(total).Cmp(limit) >= 0 {
			detail := fmt.Sprintf("%s is %.2f, breaching the %.2f%% %s loss limit.", p.prefix, decimal(total), cfg[p.config], p.period)
			rules = append(rules, rule{p.name, decimal(limit), decimal(total), iso(p.end), detail})
			rec = "HALTED"
			rationale = "Realized losses breached one or more drawdown limits. Halt new entries and focus on review."
		}
		if i == 0 && float64(count) >= cfg["losing_streak_n"] {
			hours := cfg["cooldown_hours"]
			if hours > 24*366*10000 {
				return nil, errors.New("invalid interval")
			}
			days := int(hours / 24)
			until := last.AddDate(0, 0, days).Add(time.Duration(math.RoundToEven((hours-float64(days*24))*3.6e9)) * time.Microsecond)
			if until.Year() > 9999 {
				return nil, errors.New("cooldown exceeds calendar")
			}
			if until.After(asOf) {
				detail := fmt.Sprintf("%d consecutive losing closes; last loss exit %s.", count, iso(last))
				rules = append(rules, rule{"losing_streak_cooldown", cfg["losing_streak_n"], count, iso(until), detail})
				if rec != "HALTED" {
					rec = "COOLDOWN"
					rationale = "Recent losing closes triggered a cooldown. Avoid new entries until the cooldown expires."
				}
			}
		}
	}
	quality := "OK"
	for _, w := range warnings {
		quality = "PARTIAL"
		if !strings.HasPrefix(w, "Inferred missing realized_pnl from outcome.pnl_dollars") {
			rec = "HALTED"
			rationale = "Trader-memory state is incomplete. Halt new entries until the reported data warnings are repaired and the circuit breaker is rerun."
			rules = append(rules, rule{"incomplete_state_data", "OK_OR_EMPTY_STATE", "PARTIAL", nil, "Trader-memory state is incomplete; repair the reported data warnings and rerun the circuit breaker before taking new trade risk."})
			break
		}
	}
	return object{"schema_version": "1.0", "calendar": "crypto", "as_of_date": day.Format(time.DateOnly), "generated_at": iso(time.Now().UTC()),
		"metrics": metrics, "account_size": in.Capital, "config": cfg, "recommendation": rec, "rationale": rationale,
		"triggered_rules": rules, "warnings": warnings, "data_quality": quality}, nil
}
func main() { plugin.Main(id, analyze) }
