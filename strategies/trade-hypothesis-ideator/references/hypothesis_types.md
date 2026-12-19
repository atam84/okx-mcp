# Hypothesis Types

## Mapping to entry_family
- `breakout` -> `pivot_breakout` (exportable)
- `earnings_drift` / `gap_continuation` -> `gap_up_continuation` (exportable)
- `momentum` / `pullback` / `regime_shift` -> `research_only` (not exportable in v1)

## Notes
- `edge-finder-candidate/v1` supports only `pivot_breakout` and `gap_up_continuation`.
- `gap_open_scored` is treated as research-only until v2 support is added.

## Crypto (okx-mcp)

A bundle with `"market": "crypto"` is never exported: `edge-finder-candidate/v1`
describes the US-equity pipeline. Every crypto family below is research-only, validated
with `backtest-expert --market crypto-spot|crypto-perp` and `residual-edge-analyzer`
against a BTC baseline.

| Family | Mechanism to state | Typical features |
|---|---|---|
| `funding_extreme` | Crowded positioning unwinds; the crowded side pays funding while it waits | funding rate (8h-normalised), funding percentile, open interest change |
| `liquidation_cascade` | Forced selling or buying overshoots, then reverts | liquidation volume, open interest drop, wick size |
| `open_interest_divergence` | Price moves without new positioning (or the reverse) | open interest change against price change |
| `range_breakout` | A 24/7 range breaks with volume; there is no opening range | N-day high/low, volume, ATR |
| `session_liquidity` | Asia, Europe and US hours, and weekends, trade differently | hour of day (UTC), weekday, spread |
| `btc_relative` | Strength or weakness against BTC rather than in dollars | returns against BTC, BTC dominance |
| `regime_filter` | The setup only works in some crypto regimes | crypto-regime-analyzer zone |
| `basis_carry` | Perpetual premium over Spot, collected by holding the hedge | perp-Spot basis, funding |

Opening-gap families (`gap_up_continuation`, earnings gaps) do not apply: a 24/7
market has no session open. Pass 2 warns on crypto cards whose entry relies on one
(CME futures gaps and exchange outages excepted).
