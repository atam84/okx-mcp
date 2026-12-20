---
name: drawdown-circuit-breaker
description: "Losses, streaks and suspension recommendation. Advisory only."
---

# Drawdown Circuit Breaker

## Use with okx-mcp

Consult the [Go plugin guide](../../plugins/drawdown-circuit-breaker/SKILL.md) for the current calculation and limitations. Use `list_skills` for a fictional example. Check that `drawdown-circuit-breaker` is enabled in `list_plugins` before calling `run_skill` with that name and a `data` object.

**Input** — theses with unique thesis_id, ticker, status and status_history. Positive numeric account_size, explicit ISO as_of date or timestamp, optional positive CircuitConfig settings. UTC crypto days.

**Result** — Losses, streaks and suspension recommendation. Advisory only.

Keep credentials and file paths out of the request. Treat results as advisory. If the plugin is unavailable, report that to the user.

<details>
<summary>Historical methodology and standalone workflow</summary>

The following material documents the original design. Only the calculation above is available in okx-mcp. Ignore retired command and installation instructions. See the [archived guide](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/drawdown-circuit-breaker/SKILL.md) for the original CLI examples.

## Overview

Evaluate whether the trader should take new trade risk today based on account-level realized P&L and recent terminal trade outcomes. This skill reads trader-memory-core thesis YAML files only. It produces a `circuit_breaker_decision` artifact that complements the market-side `exposure_decision` from exposure-coach.

The circuit breaker is a recommendation and recordkeeping tool. It does not replace human judgment, and it does not enforce broker-side blocks or automated order rejection.

## When to Use

- Before screening or sizing any new trade candidate, and before placing a crypto order through okx-mcp
- After a losing trade or partial trim to check whether a cooldown is active
- During daily planning when trader-memory-core contains recent closed or partially closed positions
- As a workflow gate before swing-opportunity-daily proceeds to candidate generation
- When reviewing whether daily, weekly, or monthly loss limits have been breached

## Workflow

### Step 1: Read Trader Memory State

Point the script at the thesis state directory:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/drawdown-circuit-breaker/SKILL.md#L36)

The script scans every `th_*.yaml` file and reads realized P&L from each thesis `status_history[]` ledger entry. It does not use `_index.json` for P&L, because the index is a lightweight lookup file and does not contain the required realized-P&L ledger.

After validating each file, the script groups valid theses by the case-sensitive, whitespace-trimmed `thesis_id`. If two or more valid files share an ID, it excludes the entire duplicate group from P&L and losing-streak calculations, reports every actual source path, and returns `PARTIAL` + `HALTED` until the duplicate state is repaired and the decision is rerun. `metrics.theses_scanned` counts only accepted theses with unique IDs.

If the state directory is missing or is an empty directory, the skill returns `TRADING_ALLOWED` with `data_quality: EMPTY_STATE` so a new user is not blocked by the absence of history. If the configured state path exists but is not a directory, the skill fails closed as incomplete state data.

If state exists but a thesis, ledger event, or terminal result must be skipped or conflicts with another recorded value, the skill fails closed with `data_quality: PARTIAL`, `recommendation: HALTED`, and an `incomplete_state_data` rule. Repair the warnings and rerun before taking new risk. The one recoverable exception is a finite terminal `outcome.pnl_dollars` fallback for a legacy thesis with no realized-P&L ledger entry; it remains visible as `PARTIAL` but does not by itself override the calculated recommendation. For `ACTIVE`, `PARTIALLY_CLOSED`, `CLOSED`, and `INVALIDATED` theses, each history event must be an object with a recognized `status` and parseable `at`, and the last history status must match the thesis status. `ACTIVE` and `PARTIALLY_CLOSED` theses must also carry entry actuals; `PARTIALLY_CLOSED` must carry a position. Malformed, stale, or skeletal lifecycle history disqualifies terminal fallback and halts. Ledger-shaped events whose `realized_pnl` is missing, untyped, or non-finite also halt instead of being coerced.

### Step 2: Evaluate Circuit Breaker Rules

The default rules are:

| Rule | Default | Triggered State | Release |
|------|---------|-----------------|---------|
| Max daily loss | 2.0% of account | HALTED | Next 00:00 UTC (xnys: next ET session) |
| Losing streak cooldown | 2 terminal losing theses | COOLDOWN | 24 hours after latest loss exit |
| Weekly drawdown halt | 5.0% of account | HALTED | Next Monday 00:00 UTC (xnys: first ET session of next week) |
| Monthly drawdown halt | 8.0% of account | HALTED | 1st of next month 00:00 UTC (xnys: first ET session of next month) |

Crypto trades 24/7, so by default (`--calendar crypto`) days are UTC days,
weeks run from Monday 00:00 UTC (like OKX's daily candles and okx-mcp's
buckets) and months from the 1st at 00:00 UTC; a halt lifts at the next such
boundary, weekends included. Date-only producer timestamps from
`trader-memory-core` count on the named UTC day. `--calendar xnys` restores the
original US cash-equity rules: `America/New_York` days, and halts that lift on
the next XNYS session. Set `--as-of` for deterministic evaluation; date-only
`--as-of` values cover the full day in the calendar's timezone, while
timestamp values exclude future events after that time:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/drawdown-circuit-breaker/SKILL.md#L72)

The limits are percentages of the account, not of price moves, so the
defaults suit crypto too; lower them (for example `--max-daily-loss-pct 1`)
when trading with leverage.

### Step 3: Override Thresholds When Needed

Override individual thresholds on the CLI:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/drawdown-circuit-breaker/SKILL.md#L88)

Or provide a JSON config file:

```json
{
  "max_daily_loss_pct": 1.5,
  "losing_streak_n": 3,
  "cooldown_hours": 48,
  "weekly_drawdown_pct": 4.0,
  "monthly_drawdown_pct": 6.0
}
```

CLI arguments override config-file values.

### Step 4: Interpret the Decision

Use the generated decision as a gate for new trade risk:

| Recommendation | Meaning |
|----------------|---------|
| TRADING_ALLOWED | No circuit breaker rule is active; new trade risk may proceed through the rest of the workflow |
| COOLDOWN | Do not open new positions; continue managing existing positions and review the recent losses |
| HALTED | Stop new entries because a drawdown limit is active or account-state data is incomplete; repair/rerun any data warnings before proceeding |

Existing position management remains a human decision. The circuit breaker is designed to prevent new risk escalation after realized damage, not to force liquidation.

Time-based rules carry an ISO 8601 `active_until`. The non-time-based `incomplete_state_data` rule uses `active_until: null`; its Markdown report says the halt lasts until the state is repaired and the decision is rerun.

## Output Format

The script writes `circuit_breaker_decision_YYYY-MM-DD_HHMMSS.json` and, unless `--json-only` is set, a matching markdown report.

```json
{
  "schema_version": "1.0",
  "generated_at": "2026-07-02T16:00:00+00:00",
  "as_of_date": "2026-07-02",
  "calendar": "xnys",
  "recommendation": "COOLDOWN",
  "triggered_rules": [
    {
      "rule": "losing_streak_cooldown",
      "threshold": 2,
      "observed": 2,
      "active_until": "2026-07-02T15:30:00-04:00",
      "detail": "2 consecutive losing closes; last loss exit 2026-07-01T15:30:00-04:00."
    }
  ],
  "metrics": {
    "realized_pnl_today": 0.0,
    "realized_pnl_wtd": -250.0,
    "realized_pnl_mtd": -250.0,
    "consecutive_losses": 2,
    "last_loss_exit_at": "2026-07-01T15:30:00-04:00",
    "theses_scanned": 12
  },
  "account_size": 100000.0,
  "config": {
    "max_daily_loss_pct": 2.0,
    "losing_streak_n": 2,
    "cooldown_hours": 24.0,
    "weekly_drawdown_pct": 5.0,
    "monthly_drawdown_pct": 8.0
  },
  "data_quality": "OK",
  "warnings": [],
  "rationale": "Recent losing closes triggered a cooldown. Avoid new entries until the cooldown expires."
}
```

## Calendars

The decision records its `calendar`. With `crypto` (default), `active_until`
is 00:00 UTC of the release day and no exchange calendar is needed. With
`xnys`, install `requirements.txt`: daily, weekly, and monthly halt dates use
actual XNYS sessions, and the halt ends at 00:00 America/New_York on the next
eligible session date, not at that session's opening bell. Use `--as-of` for
deterministic evaluation.

## Resources

- `scripts/check_circuit_breaker.py` - Main CLI and rule engine
- `references/circuit_breaker_framework.md` - Rule definitions, defaults, and data-source notes
- `skills/trader-memory-core/schemas/thesis.schema.json` - Source schema for thesis state

## Key Principles

1. **Realized damage only** - Use recorded realized P&L, not unrealized P&L or thesis-level cumulative fields for daily calculations.
2. **Survival first** - A circuit breaker exists to prevent escalation after losses.
3. **Advisory, not automatic execution** - The output informs the workflow gate; it does not place, cancel, or block broker orders.
4. **Fail closed on incomplete state** - Empty state allows a new user to begin, but malformed, discarded, conflicting, or non-finite risk data returns `PARTIAL` + `HALTED` without crashing. A finite legacy outcome fallback is reported as recoverable `PARTIAL` and remains non-blocking.

</details>
