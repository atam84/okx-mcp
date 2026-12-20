---
name: trade-performance-coach
description: "Process review, verdict and next-session rules."
---

# Trade Performance Coach

## Use with okx-mcp

Consult the [Go plugin guide](../../plugins/trade-performance-coach/SKILL.md) for the current calculation and limitations. Use `list_skills` for a fictional example. Check that `trade-performance-coach` is enabled in `list_plugins` before calling `run_skill` with that name and a `data` object.

**Input** — record with trade_id or review_id, optional planned, actual and risk_plan objects. Use boolean flags and numeric risk_r in R units.

**Result** — Process review, verdict and next-session rules.

Keep credentials and file paths out of the request. Treat results as advisory. If the plugin is unavailable, report that to the user.

<details>
<summary>Historical methodology and standalone workflow</summary>

The following material documents the original design. Only the calculation above is available in okx-mcp. Ignore retired command and installation instructions. See the [archived guide](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/trade-performance-coach/SKILL.md) for the original CLI examples.

## Overview

Trade Performance Coach reviews recorded trade outcomes and journal evidence to
help a human trader improve their decision process. It converts closed-trade
records, postmortem findings, risk rules, and optional market-regime context into
an evidence-based coaching report covering:

- process adherence
- risk discipline
- execution quality
- possible trading-behavior patterns
- next-session operating rules
- coach questions for reflection

This skill is intended to fill the support role that a risk manager, desk lead,
or trading coach might provide in a professional trading environment. It is
strictly a process-review skill: it never recommends entering, exiting, buying,
selling, shorting, holding, or sizing a specific security.

## When to Use

Use this skill when any of the following are true:

- A trade has been closed and the user wants a post-trade coaching review.
- A partial close occurred and the user wants to inspect sizing, stop, or exit behavior.
- The user has `trader-memory-core` thesis records and `signal-postmortem` findings and wants next-session operating rules.
- The user wants a monthly review of recurring process, risk, execution, or behavior patterns.
- The user asks for a risk-manager style review of their own recorded trades.
- The user asks whether a loss was a process error, execution error, market environment issue, or acceptable variance.
- The user wants possible FOMO, revenge-trade, overconfidence, hesitation, stop-moving, or size-creep patterns flagged with evidence.

## When Not to Use

Do not use this skill to:

- Pick stocks or rank trade candidates.
- Approve or reject a live trade as financial advice.
- Place orders or draft broker instructions.
- Provide therapy, mental-health diagnosis, or personality assessment.
- Infer private psychological traits beyond the trade evidence supplied.
- Shame the user for losses or rule violations.
- Replace `trader-memory-core`; this skill consumes journal/thesis records and produces coaching findings.

If the input is incomplete, default to `REVIEW_REQUIRED` or `journal_only` mode and ask for missing records rather than inventing evidence.

## Inputs

Minimum useful input is one recorded trade or one monthly aggregate.

Preferred fields:

```yaml
review_type: single_trade | partial_close | monthly_aggregate
trade_id: string
ticker: string
outcome: win | loss | breakeven | mixed
planned:
  thesis: string
  entry: number
  stop: number
  target: number
  risk_r: number
  thesis_recorded_before_entry: boolean
  setup_confirmed: boolean
  market_regime: allowed | restrictive | cash_priority | unknown
actual:
  entry: number
  exit: number
  risk_r: number
  portfolio_heat_r: number
  stop_moved: boolean
  stop_move_planned: boolean
  entry_before_confirmation: boolean
  traded_against_regime: boolean
risk_plan:
  max_risk_per_trade_r: number
  max_portfolio_heat_r: number
  max_weekly_loss_r: number
postmortem:
  root_cause: thesis_quality | execution | risk_sizing | market_environment | rule_violation | randomness | unknown
  notes: [string]
journal:
  reflection: string
  emotions: [string]
monthly:
  trades: [object]
  consecutive_losses: number
  rule_violations: number
```

The script tolerates partial records. Missing evidence is marked as `unclear`.

For the numeric fields actually evaluated (`planned.risk_r`, `actual.risk_r`,
`risk_plan.max_risk_per_trade_r`, `actual.portfolio_heat_r`,
`risk_plan.max_portfolio_heat_r`, and `monthly.consecutive_losses`), supplied
non-null values must be finite and nonnegative. Numeric strings and zero are
accepted; consecutive losses must be a whole number. Booleans, negative values,
NaN, infinity, malformed strings, and conversion overflow are rejected. An
explicitly invalid maximum never falls back to planned risk. Missing/null fields
retain the partial-record behavior. The CLI validates every source record,
including multiple inputs, and returns exit code 2 with a field-specific error
before creating or modifying reports when a numeric value is invalid.

This skill remains beta. Numeric validation does not establish production
readiness; report-ID path safety and the documented shallow multi-input wrapper
still require separate assessment.

## Workflow

### Step 1 — Collect source records

Collect the most recent closed trade record, postmortem, risk plan, and journal notes.

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/trade-performance-coach/SKILL.md#L141)

### Step 2 — Evaluate process adherence

Compare actual actions against the user's documented plan and rules. Check for:

- missing pre-entry thesis
- setup confirmation skipped
- trade taken against market-regime gate
- stop moved without a pre-defined rule
- exit / partial close inconsistent with plan
- incomplete record quality

### Step 3 — Evaluate risk discipline

Compare actual risk and heat against the risk plan. Check for:

- per-trade risk above max
- portfolio heat above max
- weekly loss or consecutive-loss escalation
- oversized trade after a winner or loser
- correlated exposure if provided

### Step 4 — Evaluate execution quality

Classify entry, stop, exit, add, trim, and review behavior. Separate clean-process losses from execution mistakes.

### Step 5 — Detect possible behavior patterns

Use evidence from journal notes and action flags to tag possible trading behavior patterns. Always tie a tag to evidence and use non-diagnostic language.

Supported MVP tags:

- `fomo_entry`
- `revenge_trade`
- `premature_exit`
- `overconfidence_after_winner`
- `stop_moved`
- `size_creep`
- `hesitation`
- `rule_drift`
- `overleverage` (crypto perpetual swaps, see below)
- `no_pattern_detected`

### Step 6 — Produce next-session operating rules

Convert findings into temporary, concrete guardrails. Examples:

- require thesis record and screenshot before the next entry
- cap risk at 0.5R for the next two trades after a rule violation
- switch to review-only mode after repeated revenge-trade evidence
- do not chase a missed entry; add to watchlist for the next valid setup

### Step 7 — Human decision gate

End every report with a human decision gate. The default action is `journal_only`.

Allowed actions:

```text
accept_rules / modify_rules / defer / journal_only
```

## Crypto (OKX): Spot pairs and perpetual swaps

A record for an OKX trade uses the same shape plus a few optional fields. Without them
the review is unchanged.

```yaml
ticker: BTC-USDT-SWAP          # or a Spot pair: BTC-USDT
direction: SHORT               # LONG (default) or SHORT; required for a perpetual
planned:
  entry: 78000
  stop: 80000
  market_regime: RISK_OFF      # a crypto-regime-analyzer zone, or allowed / restrictive / cash_priority
  pre_trade_gate: GO           # pre-trade-discipline-gate decision when the order was placed
  circuit_breaker: TRADING_ALLOWED   # drawdown-circuit-breaker recommendation at that time
actual:
  leverage: 5                  # leverage set on OKX for the instrument
  liquidation_price: 92673.26  # estimate from the crypto position sizer or okx-mcp get_positions
  stop: 80000                  # optional: the stop actually in place, if it differs from the plan
risk_plan:
  max_leverage: 10
```

What the review adds:

- **Regime.** `RISK_ON` and `NEUTRAL` are allowed. `RISK_OFF` misses the regime gate
  for a long (critical) but not for a short: the zone describes a defensive market, it
  does not forbid a short. With no direction it is `unclear` (warning).
  `restrictive` and `cash_priority` remain instructions not to add risk and bind both
  directions.
- **Order flow.** okx-mcp's flow is crypto regime, then the drawdown circuit breaker,
  then the pre-trade gate, and an order only on `GO`. An order placed on `NO_GO` (or
  with no actionable order) is critical, on `REVIEW_REQUIRED` a warning, and a position
  opened during `COOLDOWN` or `HALTED` is critical. The next-session rule then asks for a
  `GO` before the next order.
- **Leverage.** Leverage above `risk_plan.max_leverage` is critical. A liquidation price
  at or before the stop (at or above it for a long, at or below it for a short) is
  critical: the stop could not limit the loss. Either one tags `overleverage` and adds a
  rule to size the next two trades from the stop with the crypto position sizer
  (`skills/position-sizer/scripts/crypto_position_sizer.py`).
- **Journal language.** "aped in", "pumping", "rekt", "50x", "max leverage" and
  "all-in" are read as possible FOMO, revenge or overleverage evidence.
- **Validation.** A direction other than LONG/SHORT, an unknown gate or breaker value, a
  leverage below 1 or a negative liquidation price is rejected (exit code 2), not read
  as missing.

Where the facts come from: `trader-memory-core` (entry, stop, exit, direction), the
pre-trade gate and circuit-breaker JSON reports (their `overall_decision` and
`recommendation`), and okx-mcp's `get_positions` (leverage, liquidation price). On a
24/7 market, "next session" in the operating rules means the next UTC day.

The coach reads only the record it is given: it has no network access and cannot place,
change or cancel an order.

## Output

The skill produces a JSON report and optionally a Markdown report.

Required top-level JSON fields:

- `schema_version`
- `review_type`
- `review_id`
- `overall_verdict`
- `summary`
- `scores`
- `process_adherence_findings`
- `risk_manager_notes`
- `execution_quality_assessment`
- `behavioral_pattern_tags`
- `next_session_operating_rules`
- `coach_questions`
- `human_decision_gate`
- `disclaimer`

Verdicts:

| Verdict | Meaning |
|---|---|
| `OK` | No material process violation found. Outcome appears compatible with the plan. |
| `WARN` | Minor process or record-quality concern. |
| `REVIEW_REQUIRED` | Meaningful process, risk, or behavior finding before next similar trade. |
| `RULE_VIOLATION` | Explicit user rule appears to have been broken. |
| `COOL_DOWN` | Repeated violations, drawdown/revenge pattern, or escalation suggests review-only mode. |

## Example Command

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/skills/trade-performance-coach/SKILL.md#L294)

## Resources

Read these selectively when invoked:

- `references/review-framework.md` — five-axis review model, scoring, verdicts
- `references/behavior-tags.md` — behavior tag definitions and evidence rules
- `references/risk-review-checklist.md` — risk manager checklist and severity rules
- `references/output-contract.md` — JSON output contract and schema notes
- `references/hermes-integration.md` — suggested Hermes `/post-trade-coach` and monthly coaching integration
- `assets/performance_coach_report.schema.json` — machine-readable output schema
- `scripts/review_trade_performance.py` — deterministic local reviewer

## Guardrails

- This is process-review support, not financial advice.
- Do not recommend buying, selling, shorting, holding, or sizing a specific security.
- Do not provide therapy or mental-health diagnosis.
- Do not infer personality traits.
- Do not shame or moralize the user.
- Tie every behavior tag to evidence.
- Use "possible pattern" language for behavior tags.
- Always include a human decision gate.
- Default to journal/review mode when data is incomplete.

</details>
