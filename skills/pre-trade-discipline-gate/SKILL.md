---
name: pre-trade-discipline-gate
description: "Checklist per candidate and overall_decision. Does not authorize orders."
---

# Pre-Trade Discipline Gate

## Use with okx-mcp

Consult the [Go plugin guide](../../plugins/pre-trade-discipline-gate/SKILL.md) for the current calculation and limitations. Use `list_skills` for a fictional example. Check that `pre-trade-discipline-gate` is enabled in `list_plugins` before calling `run_skill` with that name and a `data` object.

**Input** — Non-empty candidates array with symbols and explicit ISO as_of date. Use decimal strings for exact risk amounts. Without external reports actionable candidates cannot receive GO.

**Result** — Checklist per candidate and overall_decision. Does not authorize orders.

Keep credentials and file paths out of the request. Treat results as advisory. If the plugin is unavailable, report that to the user.

<details>
<summary>Historical methodology and standalone workflow</summary>

The following material documents the original design. Only the calculation above is available in okx-mcp. Ignore retired command and installation instructions. See the [archived guide](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/pre-trade-discipline-gate/SKILL.md) for the original CLI examples.

## Overview

Evaluate whether a planned manual order should proceed before it is placed at the broker. This skill reads a local checklist plus optional market-regime, circuit-breaker, and trader-memory-core artifacts. It produces a `pre_trade_discipline_decision` artifact and can link that artifact back to the related thesis without changing the thesis review schedule.

The gate is intentionally offline. It does not place orders, cancel orders, call a broker API, or fetch market data.

## When to Use

- Immediately before placing any entry order, including before calling okx-mcp's `place_order`
- When a candidate has passed chart validation and position sizing
- After a recent loss, to avoid revenge trades during the cooldown window
- When the workflow has an upstream `exposure_decision` and `circuit_breaker_decision`
- When you want checklist adherence to be visible in later trader-memory-core reviews

## Workflow

### Step 1: Prepare the Checklist

Create a JSON or YAML file with candidate answers. Only actionable manual-order intents are gated. Watchlist and ignore intents are journaled as `NO_ACTIONABLE_ORDERS`.

```json
{
  "candidates": [
    {
      "symbol": "AAPL",
      "thesis_id": "th_aapl_gm_20260703_0001",
      "order_intent": "ENTRY_READY",
      "entry_in_written_plan": true,
      "stop_predefined": true,
      "size_within_plan": true,
      "planned_risk_dollars": 500,
      "actual_risk_dollars": 500,
      "notes": "Entry matches the journaled breakout plan."
    }
  ]
}
```

For crypto, the symbol is the OKX instrument ID and the risk amounts are in
the account currency (USDT):

```json
{"candidates": [{"symbol": "BTC-USDT-SWAP", "thesis_id": "th_btcusdtswap_rev_20261110_a4cf",
  "order_intent": "MANUAL_ORDER", "entry_in_written_plan": true, "stop_predefined": true,
  "size_within_plan": true, "planned_risk_dollars": 50, "actual_risk_dollars": 48}]}
```

Actionable intents are `ENTRY_READY`, `ACTIONABLE`, `ACTIONABLE_DAY1`, and `MANUAL_ORDER`. Non-actionable intents such as `WATCHLIST`, `DELAYED_EP_WATCH`, `PEAD_HANDOFF`, `IGNORE`, and `REJECTED` are recorded but do not create an order permission.

Provide both `planned_risk_dollars` and `actual_risk_dollars` for every actionable candidate. Use a finite, non-negative number or numeric string; zero is valid. Treat missing values, booleans, non-numeric strings, `NaN`, infinities, and negative values as `REVIEW_REQUIRED` inputs and review them before placing an order.

### Step 2: Run the Gate

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/pre-trade-discipline-gate/SKILL.md#L69)

With okx-mcp, the order of operations before any `place_order` is:

1. `crypto-regime-analyzer` writes `crypto_regime.json`.
2. `drawdown-circuit-breaker` writes its decision from the trader-memory-core state.
3. This gate reads both plus the checklist:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/pre-trade-discipline-gate/SKILL.md#L85)

4. Call `place_order` only when the decision is `GO`. The gate is advisory: the
   okx-mcp server does not check it, so following it is the caller's discipline.

Set `--as-of` for deterministic testing or backfills:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/pre-trade-discipline-gate/SKILL.md#L99)

Bare dates in trader-memory-core state (a close recorded as `2026-11-09`) and
date-only `--as-of` values are UTC days by default (`--calendar crypto`);
`--calendar xnys` reads them as America/New_York days, as the original skill
did. The revenge window is elapsed hours either way (`--revenge-window-hours`,
default 24).

### Step 3: Interpret the Decision

| Decision | Meaning |
|---|---|
| `GO` | All actionable manual-order candidates passed the checklist and upstream gates |
| `REVIEW_REQUIRED` | Inputs are missing, unknown, or journaling failed; do not place orders until reviewed |
| `NO_GO` | At least one actionable candidate violated a discipline rule |
| `NO_ACTIONABLE_ORDERS` | The file contains no actionable manual orders; nothing should be placed |

By default the CLI exits `0` for every valid decision and exits `1` only for input or runtime errors. Use `--fail-on-non-go` when a shell pipeline should return `2` for any non-`GO` decision.

## Rules

The gate blocks an actionable candidate when:

- The entry is not confirmed in the written plan
- The stop is not predefined
- The size is not confirmed within plan
- Either risk-dollar field is missing or is not a finite, non-negative number (`REVIEW_REQUIRED`)
- `actual_risk_dollars` exceeds `planned_risk_dollars`
- trader-memory-core has a losing exit or partial loss inside the revenge window
- exposure-coach recommendation is `REDUCE_ONLY` or `CASH_PRIORITY`
- With a crypto-regime-analyzer report, the regime asks for review
  (`REVIEW_REQUIRED`) instead of blocking outright, because its zones are
  descriptive heuristics: `RISK_ON` and `NEUTRAL` pass; `RISK_OFF`, `UNKNOWN`,
  a missing zone or time, a report older than `--max-regime-age-hours`
  (default 24), and one dated after the evaluation time all need review
- drawdown-circuit-breaker recommendation is `COOLDOWN`, `HALTED`, or `TRADING_HALTED`

Missing or unreadable market-regime or circuit-breaker artifacts produce `REVIEW_REQUIRED` for actionable orders. If no actionable order exists, the result remains `NO_ACTIONABLE_ORDERS`.

## Outputs

The script writes:

- `pre_trade_discipline_decision_YYYY-MM-DD_HHMMSS.json`
- A matching markdown report unless `--json-only` is set
- A JSONL journal row under `state/journal/pre-trade-discipline/` when `--journal-dir` is provided

Each candidate result includes a `checklist_answers` object with the written-plan, stop, size, risk-dollar, and notes answers used for the decision, so later reviews can audit what was answered at order time. Invalid risk-dollar values are stored as JSON `null`. Valid JSON decimals that cannot round-trip through a binary float are retained as numeric strings so underflow or precision loss cannot change the gate decision.

The decision records its `calendar` and a `market_context` summary (the
regime zone, its time and age, or the exposure-coach recommendation).

If a candidate includes `thesis_id` and `--state-dir` is provided, the JSON report is linked into the thesis `linked_reports` list using trader-memory-core `link_report`. The skill does not call `mark_reviewed` and does not change monitoring review dates.

## Resources

- `scripts/check_pre_trade_discipline.py` - Main CLI and rule engine
- `references/discipline_gate_framework.md` - Rule definitions and integration notes
- `skills/trader-memory-core/schemas/thesis.schema.json` - Thesis state schema

## Key Principles

1. **Manual execution only** - The output is a pre-broker checklist gate, not an order router.
2. **Written plan first** - No written entry plan, stop, or size confirmation means no manual entry.
3. **Producer-compatible state reading** - Revenge-risk detection follows trader-memory-core timestamp and outcome behavior.
4. **Journal without review side effects** - The gate links reports to theses without advancing review schedules.

</details>
