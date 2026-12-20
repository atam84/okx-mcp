---
name: trade-hypothesis-ideator
description: "Extracted evidence and, when supplied, ranked hypothesis cards."
---

# Trade Hypothesis Ideator

## Use with okx-mcp

Consult the [Go plugin guide](../../plugins/trade-hypothesis-ideator/SKILL.md) for the current calculation and limitations. Use `list_skills` for a fictional example. Check that `trade-hypothesis-ideator` is enabled in `list_plugins` before calling `run_skill` with that name and a `data` object.

**Input** — Crypto objective, strategy_context, constraints and market_context. Optional 1-5 pass-two hypotheses with unique identifiers, evidence and kill criteria. All six scores must be in [1,5].

**Result** — Extracted evidence and, when supplied, ranked hypothesis cards.

Keep credentials and file paths out of the request. Treat results as advisory. If the plugin is unavailable, report that to the user.

<details>
<summary>Historical methodology and standalone workflow</summary>

The following material documents the original design. Only the calculation above is available in okx-mcp. Ignore retired command and installation instructions. See the [archived guide](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/trade-hypothesis-ideator/SKILL.md) for the original CLI examples.

Generate 1-5 structured hypothesis cards from a normalized input bundle, critique and rank them, then optionally export `pursue` cards into `strategy.yaml` + `metadata.json` artifacts.

## When to Use

- After gathering trade logs, journal entries, or market observations that suggest a potential edge
- When you have a structured input bundle (JSON) with evidence snippets and want falsifiable hypotheses
- To bridge qualitative observations into quantitative experiment designs
- Before committing capital to validate a new strategy idea with kill criteria

## Workflow

1. Receive input JSON bundle.
2. Run pass 1 normalization + evidence extraction.
3. Generate hypotheses with prompts:
   - `prompts/system_prompt.md`
   - `prompts/developer_prompt_template.md` (inject `{{evidence_summary}}`)
4. Critique hypotheses with `prompts/critique_prompt_template.md`.
5. Run pass 2 ranking + output formatting + guardrails.
6. Optionally export `pursue` hypotheses via Step H strategy exporter.

## Scripts

- Pass 1 (evidence summary):

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/trade-hypothesis-ideator/SKILL.md#L42)

- Pass 2 (rank + output + optional export):

[Archived standalone example](https://github.com/atam84/okx-mcp/blob/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186/strategies/trade-hypothesis-ideator/SKILL.md#L50)

## Crypto (OKX)

Add `"market": "crypto"` to the input bundle (example:
`examples/crypto_example_input.json`, a funding-extreme fade on OKX perpetuals, with two
cards in `examples/crypto_raw_hypotheses.json`).

- **Pass 1** adds a "Market structure (crypto)" section to the evidence text for the
  prompt. It lists facts the hypotheses must respect, not evidence of an edge:
  - 24/7 trading with no opening gap, UTC daily bars;
  - funding every 8 or 4 hours;
  - open interest and liquidations as OKX public data;
  - BTC beta;
  - OKX costs;
  - no Spot shorts;
  - weekend liquidity.
- **Pass 2** warns on cards whose entry relies on an opening gap. For pursue cards, the
  next actions point to `backtest-expert --market crypto-perp` (fees, slippage,
  funding) and to `residual-edge-analyzer` against a BTC baseline.
- **Export**: `--export-strategies` exports nothing for a crypto bundle.
  `edge-finder-candidate/v1` describes the US-equity pipeline (S&P 500 universe,
  per-share costs, sector caps, opening-gap entries). The manifest records why
  (`skipped_reason`).

Crypto hypothesis families (funding extremes, liquidation cascades, open-interest
divergence, 24/7 range breakouts, session liquidity, BTC-relative strength, regime
filters, basis carry) are listed in `references/hypothesis_types.md`. The scripts read
local files only and place no orders.

## Output

- `hypothesis_cards_<date>.json` — Ranked hypothesis cards with verdicts (`pursue`, `revise`, `discard`)
- `hypothesis_cards_<date>.md` — Human-readable summary with experiment designs and kill criteria
- `strategy_<hypothesis_id>.yaml` — (Optional) Edge-finder-compatible strategy export for `pursue` cards
- `metadata_<hypothesis_id>.json` — (Optional) Provenance metadata for exported strategies

## Resources

- `references/hypothesis_types.md` — Taxonomy of hypothesis patterns (mean-reversion, momentum, event-driven, etc.), with crypto families
- `references/evidence_quality_guide.md` — Criteria for rating evidence strength and sample size requirements

</details>
