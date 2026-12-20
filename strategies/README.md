# Strategy research and validation

**English** · [Français](README.fr.md)

These four agent guides and Python modules originated in [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills) at commit `163ceb4`, November 8, 2026. The [MIT license](LICENSE) is preserved. For journal and risk analysis, see [skills](../skills/README.md).

Each module exposes one audited calculation through an independent [Go plugin](../README.md#analysis-catalog). The modules can run in [RO or RW](../README.md#ro-and-rw-modes). No score, diagnosis or recommendation submits an order. The standalone Python commands provide additional reporting and research workflows.

## Research workflow

1. **[trade-hypothesis-ideator](trade-hypothesis-ideator/SKILL.md)** extracts evidence from a crypto context and optionally ranks one to five supplied cards. It does not call a model. Ties keep their original order. The Python workflow includes crypto market structure in its prompt and skips the US equity export pipeline. See the [context](trade-hypothesis-ideator/examples/crypto_example_input.json) and [sample cards](trade-hypothesis-ideator/examples/crypto_raw_hypotheses.json).
2. **[backtest-expert](backtest-expert/SKILL.md)** scores a backtest summary. Run a [historical replay](../README.md#backtesting-and-reports) separately. Choose `crypto-spot` or `crypto-perp`. Input rates are percentages and average losses are positive magnitudes. The model defaults to 0.10% Spot or 0.05% perpetual fees per side, 0.05% slippage per side and 0.01% funding per eight hours held for perpetuals. These are model assumptions. Use `costs_included` for net results. A nonpositive expectancy at 1.5 times modeled costs triggers `friction_sensitive`. A nonpositive result only at twice the cost triggers `thin_friction_margin`.
3. **[residual-edge-analyzer](residual-edge-analyzer/SKILL.md)** fits aligned return series to one to ten factors. Inspect coefficients, Newey–West errors and residuals. Align dates, currency units and costs before fitting. The Python [baseline builder](residual-edge-analyzer/scripts/build_crypto_baselines.py) can fetch public BTC and ETH closes. The standalone crypto report uses 365-day annualization and a 91-day rolling window.
4. **[strategy-pivot-designer](strategy-pivot-designer/SKILL.md)** consumes consecutive evaluations of the same strategy, in order. The latest evaluation can reveal tail risk. Two runs allow cost and overfitting checks. Three allow a plateau test. A missing profit factor can require review even when scores are declining. Crypto pivots in the Python workflow are research-only.

The Python ideator includes its own copy of the [candidate contract](trade-hypothesis-ideator/scripts/pipeline/candidate_contract.py). The pivot designer checks that contract locally. The original upstream repository is not required.

## Tests and extensions

Use the [shared offline tests](../skills/README.md#tests) and [MCP reference corpus](../README.md#replay-reference-cases). To extend the system, [create a skill](../README.md#create-a-skill) to describe a workflow or [create a plugin](../README.md#create-a-go-plugin) to implement a calculation.
