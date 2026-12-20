---
name: weekly-performance-digest
description: "Trade counts, realized P&L and weekly performance metrics."
---

# Weekly Performance Digest

## Use with okx-mcp

Consult the [Go plugin guide](../../plugins/weekly-performance-digest/SKILL.md) for the current calculation and limitations. Use `list_skills` for a fictional example. Check that `weekly-performance-digest` is enabled in `list_plugins` before calling `run_skill` with that name and a `data` object.

**Input** — theses array of distinct closed trades already selected for the week, with cumulative outcome.pnl_dollars and optional outcome.pnl_pct in percentage points. MIXED sums are unconverted.

**Result** — Trade counts, realized P&L and weekly performance metrics.

Keep credentials and file paths out of the request. Treat results as advisory. If the plugin is unavailable, report that to the user.

<details>
<summary>Historical methodology and standalone workflow</summary>

The following material documents the original design. Only the calculation above is available in okx-mcp. Ignore retired command and installation instructions. See the [archived guide](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/weekly-performance-digest/SKILL.md) for the original CLI examples.

## Overview

Weekly Performance Digest aggregates the trades you closed during a week into a single
performance report. It reads CLOSED theses tracked by `trader-memory-core`
(`state/theses/th_*.yaml`), computes headline metrics (win rate, expectancy, profit
factor, R-multiple, MAE/MFE), breaks results down across several pattern dimensions
(source skill, exit reason, thesis type, sector, mechanism tag, screening grade), and
surfaces the week's biggest winners, losers, and lessons. Output is a JSON record plus
a human-readable Markdown report. Pure calculation — no API key required.

## When to Use

- At the end of a trading week to review aggregate realized performance
- To measure win rate and expectancy across all closed positions
- To see which source skills, exit reasons, sectors, or mechanisms drove wins vs losses
- To feed a month-end review (combine four weekly digests) or a postmortem
- For a quick "what worked / what didn't" snapshot grounded in real closed trades

## When Not to Use

- For a single-trade deep review — use `trade-performance-coach`
- For signal-level true/false-positive classification — use `signal-postmortem`
- For buy/sell recommendations or position sizing — this skill is descriptive only

## Workflow

### Step 1: Run the digest for a week

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/weekly-performance-digest/SKILL.md#L42)

Defaults: `--state-dir state/theses`, `--from-date` = 7 days before `--to-date`,
`--to-date` = today, `--output-dir reports/`. With no date flags it digests the
trailing 7 days.

For a whole Monday-to-Sunday UTC week, pass `--week` instead of the dates:
`--week last` (the last complete week), `--week current` (this Monday to today) or an
ISO week such as `--week 2026-W45`. Consecutive weekly digests then never share a day.

### Step 2: Read the report

The run writes `reports/weekly_digest_<to-date>.json` and
`reports/weekly_digest_<to-date>.md`. Review the Markdown for the executive summary,
metrics table, pattern breakdowns, and top winners/losers; consume the JSON downstream.

### Step 3 (optional): Feed downstream

Combine several weekly JSON digests for a monthly review, or pass the JSON to a
postmortem/coach step. The skill is descriptive — act on its findings via your normal
review process.

## How It Works

- **Trade selection.** A trade counts in a week if its `exit.actual_date` falls in
  `[from-date, to-date]` and `status == CLOSED`.
- **Win/loss.** `outcome.pnl_dollars > 0` is a winner, `< 0` a loser, `== 0` breakeven;
  `win_rate = winners / total_trades`.
- **R-multiple.** `pnl_dollars / ((entry.actual_price − exit.stop_loss) × position.shares)`.
  For futures and perpetual swaps the risk is
  `(entry − stop) × sign × position.quantity × position.multiplier` (sign −1 for a short).
  (Stop-loss is read from `exit.stop_loss`, per the real thesis schema.) R is `null` when
  the stop sits on the winning side of the entry: a stop moved there to protect a gain no
  longer measures the risk that was taken.
- **Double-counting safeguard.** A CLOSED thesis's `outcome.pnl_dollars` is the
  *cumulative* realized P&L across all trims plus the final leg. Headline metrics use
  that cumulative value over CLOSED theses only. The separate `partial_trims` block
  scans `status_history[]` of **PARTIALLY_CLOSED theses only** (still open) and is
  reported for information — it is **never** added into the headline totals/win-rate.
  A position trimmed in week 1 then closed in week 2 therefore shows as a partial trim
  in week 1 and inside week 2's CLOSED headline; that is intended, not a duplicate.

## Crypto (OKX): Spot pairs and perpetual swaps

Theses recorded by `trader-memory-core` for OKX instruments (`BTC-USDT` Spot,
`BTC-USDT-SWAP` perpetual) are digested with the rest:

- **Shorts count correctly.** A perpetual short's R-multiple uses its direction and the
  contract value, so a short stopped out above its entry is −1R.
- **Currency.** P&L stays in its settlement currency: `outcome.pnl_currency` for a
  perpetual (USDT or USDC), the quote currency for a Spot pair, USD otherwise.
  `summary.pnl_currency` names it and the Markdown shows `-5.00 USDT`, not `$`. When a
  week mixes currencies, `summary.pnl_currency` is `MIXED`, `summary.by_currency` gives
  each total, and the headline total is flagged as an unconverted sum (USDT is not USD).
- **Two more breakdowns.** `by_market` (`equity`, `futures`, `spot`, `perpetual`) and
  `by_direction` (`LONG`, `SHORT`). Two or more losing shorts with a win rate under 50 %
  add a process note to check the crypto regime before shorting again.
- **Hours.** `avg_holding_hours_winners` / `avg_holding_hours_losers` sit next to the
  day counts, which read 0 for intraday trades.
- **Partial exits** of an open perpetual report `quantity_sold` (contracts) and the
  currency of the trim.
- **Not included:** funding payments and trading fees. They are not part of the thesis
  P&L; okx-mcp's `get_positions` reports them per position.

Typical end-of-week run, on the same UTC week the drawdown circuit breaker uses:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/weekly-performance-digest/SKILL.md#L113)

The digest only reads the thesis files: it has no network access and cannot place,
change or cancel an order.

## Output Format

### JSON (`weekly_digest_<to-date>.json`)

```json
{
  "schema_version": "1.0",
  "report_type": "weekly_performance_digest",
  "period": {"from": "2026-06-13", "to": "2026-06-20"},
  "generated_at": "2026-06-20T21:39:07Z",
  "summary": {
    "total_trades": 2, "winners": 1, "losers": 1, "breakeven": 0,
    "win_rate": 0.5, "expectancy": 25.0, "profit_factor": 2.0,
    "total_realized_pnl": 50.0, "total_realized_pnl_pct": 4.17,
    "pnl_currency": "USD",
    "by_currency": {"USD": {"total_trades": 2, "total_realized_pnl": 50.0}}
  },
  "metrics": {
    "avg_winner": 100.0, "avg_loser": -50.0,
    "largest_winner": 100.0, "largest_loser": -50.0,
    "avg_holding_days_winners": 9.0, "avg_holding_days_losers": 6.0,
    "avg_holding_hours_winners": 216.0, "avg_holding_hours_losers": 144.0,
    "r_multiple_avg": 0.25, "r_multiple_stdev": 1.06,
    "avg_mae_pct": -3.75, "avg_mfe_pct": 4.5
  },
  "pattern_analysis": {
    "by_source_skill": {"...": {"wins": 1, "losses": 0, "total": 1, "win_rate": 1.0}},
    "by_exit_reason": {}, "by_thesis_type": {}, "by_sector": {},
    "by_mechanism_tag": {}, "by_screening_grade": {},
    "by_market": {}, "by_direction": {}
  },
  "partial_trims": {"count": 0, "total_realized_pnl": 0.0, "currency": "USD", "trims": []},
  "lessons": {"top_wins": [], "top_losses": [], "process_improvements": []}
}
```

### Markdown (`weekly_digest_<to-date>.md`)

Sections: `# Weekly Performance Digest`, `## Executive Summary`,
`## Performance Metrics`, `## Pattern Analysis`, `## Lessons Learned`
(`### Top Winners` / `### Top Losers` / `### Process Improvements`).

An empty week still produces a valid report with zeroed metrics (exit code 0).

## Resources

- `scripts/generate_weekly_digest.py` — digest generator (JSON + Markdown)
- `references/weekly-digest-metrics.md` — metric formulas and interpretation

## Key Principles

1. **Closed trades only for headline numbers** — cumulative `outcome.*`, keyed on exit date.
2. **No double-counting** — partial trims are informational and excluded from totals.
3. **Pattern attribution** — every win/loss is attributed across multiple dimensions.
4. **Descriptive, not prescriptive** — the digest reports; you decide.

</details>
