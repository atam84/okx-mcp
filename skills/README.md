# Analysis, risk and journal skills

**English** · [Français](README.fr.md)

These nine agent guides and Python modules originated in [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills) at commit `163ceb4`, November 8, 2026. The [MIT license](LICENSE) is preserved. The four research modules live in [strategies](../strategies/README.md).

## Choose the right interface

- **MCP** runs one offline calculation per name through a separately approved [Go plugin](../README.md#analysis-catalog). The same calls work in [RO and RW](../README.md#ro-and-rw-modes). No analysis places orders or overrides server risk controls.
- **Legacy Python** is selected explicitly with `serve -skills-dir` and a trusted checkout. [The bridge](../scripts/mcp_skills.py) accepts a fixed JSON contract. Running the underlying scripts directly can provide additional features, including local journal files and public market data.
- **Agent skills** are instructions in `SKILL.md`. The server does not automatically load these folders as executables. See [how to create a skill](../README.md#create-a-skill) and [how to develop a plugin](../README.md#create-a-go-plugin).

## Module guide

| Module | MCP calculation | Additional context for standalone workflows |
|---|---|---|
| [crypto-regime-analyzer](crypto-regime-analyzer/SKILL.md) | Combine supplied component scores into a zone and coverage measure | The standalone collector uses selected public CoinGecko and OKX routes. It normalizes funding to eight-hour intervals. |
| [technical-analyst](technical-analyst/SKILL.md) | Analyze weekly pivots and reversals from daily bars | Provide 30 consecutive completed ISO weeks, with consistent prices and an explicit cutoff. |
| [trader-memory-core](trader-memory-core/SKILL.md) | Validate a thesis and its chronological history in memory | The Python journal tracks ideas, entries, partial exits and closures. It handles Spot longs and perpetual longs and shorts. It can record to disk. |
| [drawdown-circuit-breaker](drawdown-circuit-breaker/SKILL.md) | Measure losses and streaks from supplied theses | Crypto days use UTC, weeks start Monday and months start on the first. Pass account size in the same currency as the journal. |
| [pre-trade-discipline-gate](pre-trade-discipline-gate/SKILL.md) | Check candidates, exact risk inputs and missing evidence | Standalone reports can supply market context. Missing or stale evidence may require review. Its decision is advisory. |
| [position-sizer](position-sizer/SKILL.md) | Estimate size, stop risk and fees for Spot or linear swaps | Round to the market lot. A liquidation estimate at or before the stop can block a proposed size. An order template is only data. |
| [weekly-performance-digest](weekly-performance-digest/SKILL.md) | Aggregate one cumulative result per closed trade | The standalone report selects a UTC week and handles partial reductions. Mixed currencies are never converted. |
| [trade-performance-coach](trade-performance-coach/SKILL.md) | Review a recorded trade and suggest next-session rules | Include market regime, prior decisions and leverage where known. A process review is separate from the trade outcome. |
| [signal-postmortem](signal-postmortem/SKILL.md) | Group realized five-day returns and accuracy by source and direction | The standalone recorder uses closed daily OKX candles for crypto instruments and can compare entry and exit regimes. |

## Journal workflow

Record the instrument, direction, size, contract value and timestamps consistently. The Python journal uses fractional base quantities for Spot. For contracts it computes the price change times direction, contract count and multiplier. A short reverses the price sign. Settlement currencies stay separate. Journal P&L does not automatically incorporate fees or funding.

The journal can feed the discipline gate, drawdown checks and weekly report. The coach can also use signal reviews. There is no automatic import of account positions into the journal. Map only the fields you need from `get_positions`, `get_instrument` or `get_trade_history`. Keep real records out of source control.

## Tests

From the repository root, use Python 3.12 and the shared [requirements](../requirements-skills.txt).

```sh
python3.12 -m venv .venv
source .venv/bin/activate
python -m pip install -r requirements-skills.txt
python -m pytest -q -m 'not network'
```

The [test setup](../conftest.py) isolates modules with colliding names and blocks network access during offline tests. See the [audit notes](../docs/AUDITS_PYTHON.md) and [reference tests](../README.md#replay-reference-cases) for the narrower MCP contracts.
