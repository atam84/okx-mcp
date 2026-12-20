---
name: strategy-pivot-designer
description: "Stagnation triggers and pivot recommendation."
---

# Strategy Pivot Designer

## Use with okx-mcp

Consult the [Go plugin guide](../../plugins/strategy-pivot-designer/SKILL.md) for the current calculation and limitations. Use `list_skills` for a fictional example. Check that `strategy-pivot-designer` is enabled in `list_plugins` before calling `run_skill` with that name and a `data` object.

**Input** — history with strategy_id and chronological iterations containing eval records from backtest-expert. From the second iteration an unavailable profit_factor requires review unless NO_LOSSES.

**Result** — Stagnation triggers and pivot recommendation.

Keep credentials and file paths out of the request. Treat results as advisory. If the plugin is unavailable, report that to the user.

<details>
<summary>Historical methodology and standalone workflow</summary>

The following material documents the original design. Only the calculation above is available in okx-mcp. Ignore retired command and installation instructions. See the [archived guide](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/strategy-pivot-designer/SKILL.md) for the original CLI examples.

## Overview

Detect when a strategy's backtest iteration loop has stalled and propose structurally different strategy architectures. This skill acts as the feedback loop for the Edge pipeline (hint-extractor -> concept-synthesizer -> strategy-designer -> candidate-agent), breaking out of local optima by redesigning the strategy's skeleton rather than tweaking parameters.

## When to Use

- Backtest scores have plateaued despite multiple refinement iterations.
- A strategy shows signs of overfitting (high in-sample, low robustness).
- Transaction costs defeat the strategy's thin edge.
- Tail risk or drawdown exceeds acceptable thresholds.
- You want to explore fundamentally different strategy architectures for the same market hypothesis.

## Output

- `pivot_drafts/research_only/*.yaml` — strategy_draft compatible YAML proposals
- `pivot_drafts/exportable/*.yaml` — export-ready drafts + ticket YAML for candidate-agent
- `pivot_report_*.md` — human-readable pivot analysis
- `pivot_manifest_*.json` — metadata for all generated files
- `pivot_diagnosis_*.json` — stagnation detection results

## Workflow

1. Accumulate backtest evaluation results into an iteration history file using `--append-eval`.
2. Run stagnation detection on the history to identify triggers (plateau, overfitting, cost defeat, insufficient profit factor, tail risk). A no-loss profit factor is not cost defeat; an undefined or overflowed ratio requires review.
3. If the diagnosis says `review_required`, repair or re-evaluate the underlying metrics first; do not generate pivots. If stagnation is confirmed, generate pivot proposals using three techniques: assumption inversion, archetype switch, objective reframe.
4. Review ranked proposals (scored by quality potential + novelty).
5. For exportable proposals, ticket YAML is ready for edge-candidate-agent pipeline.
6. For research_only proposals, manual strategy design needed before pipeline integration.
7. Feed the selected pivot draft back into backtest-expert for the next iteration cycle.

## Quick Commands

Append a backtest evaluation to history (creates history if new):

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/strategy-pivot-designer/SKILL.md#L49)

Detect stagnation:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/strategy-pivot-designer/SKILL.md#L59)

Generate pivot proposals:

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/strategy-pivot-designer/SKILL.md#L67)

## Crypto (OKX)

Pivots for an OKX strategy stay crypto. The crypto mode applies when the source draft
has `market: crypto`, when the latest evaluation came from `backtest-expert --market
crypto-spot|crypto-perp`, or with `--market crypto` (`--market stock` forces the stock
catalog):

- The current strategy is matched in a crypto archetype catalog. The archetypes are:
  - trend breakout and range mean reversion;
  - funding-extreme fade and liquidation-cascade reversal;
  - BTC-relative rotation;
  - basis carry and crypto regime.

  Pivots are drawn only from this catalog; see `references/strategy_archetypes.md`.
- Every crypto pivot is `research_only`. No ticket is written: the exportable families
  feed the US-equity candidate pipeline. The manifest and report say `market: crypto`.
- Drafts carry the OKX cost model and no sector caps. Their validation plan adds
  "positive at 1.5x friction" and "residual alpha beyond BTC".
- **Cost defeat** reads the crypto evaluation. Its friction model counts as the slippage
  test, and a `friction_sensitive` evaluation fires `cost_defeat` (high). A crypto cost
  defeat adds an inversion: maker entries and fewer funding settlements held.

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/strategy-pivot-designer/SKILL.md#L97)

The scripts read and write local files only.

## Resources

- `strategies/strategy-pivot-designer/scripts/detect_stagnation.py`
- `strategies/strategy-pivot-designer/scripts/generate_pivots.py`
- `references/stagnation_triggers.md`
- `references/strategy_archetypes.md`
- `references/pivot_techniques.md`
- `references/pivot_proposal_schema.md`
- `strategies/backtest-expert/scripts/evaluate_backtest.py`
- `skills/edge-strategy-designer/scripts/design_strategy_drafts.py`

</details>
