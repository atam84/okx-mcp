# Range Scanner

Ranks Spot USDT pairs for range trading (grid or sell-first tiers) from public market data the okx-mcp core supplies. Use it for the weekly scan: which liquid coins swing often without trending, and why the others are rejected.

Input: the reserved fields `instruments` (Spot USDT pairs) or `top` (the most traded live USDT pairs, 40 by default, stablecoins and wrapped assets skipped), `days` (30–90, 60 by default), `as_of` (RFC 3339) and `offline`, plus optional settings:

- `steps` (default `[0.02, 0.03, 0.05]`, 1–6 values from 0.005 to 0.5) and `mode`: `both` (default), `sell_first` (start from coins, strategy T) or `usdt_start` (start from USDT, grid).
- `capital_usdt` (100), `fee_rate` (0.0008), `span` (grid range ±0.35) and `tiers` (sell-first tiers, 4).
- `size_usdt` (order size, 50), `min_volume_usdt` (24-hour volume, 3,000,000), `max_spread_bps` (20) and `min_level_ratio` (best-price depth over the order size, 1).
- `max_decline_pct` (20), `max_efficiency_ratio` (0.05) and `min_round_trips_per_day` at the first step (1).
- `exclude` (default: all of `memecoins`, `tokenized_stocks`, `stablecoins`, `wrapped`, `commodities`; `[]` keeps them) and `extra_assets` to add base assets to a category.
- `risk_news_days` (14, at most 30), `unlock_days` (14, at most 30) and `max_unlock_pct` (1, percent of the circulating supply).

Example data: `{"top":40,"days":60,"steps":[0.02,0.03,0.05]}`

Each result has `passed` and `reasons`, then `score` (realized USDT of the grid with the best final value, as `grid_scan.py`; the best ladder in `sell_first`), the measures (`change_pct`, `avg_daily_range_pct`, `daily_vol_30d_pct`, `efficiency_ratio`, `vs_sma7_pct`, `vs_sma50_pct`), `round_trips_per_day` per step, `grids` and `ladders` (round trips, realized gain, final value per 100, edge against holding, share of time in range), `liquidity`, `risk_news` and `unlocks`. Passed results come first, by score.

Rejection reasons: `excluded_category`, `not_live`, `downtrend`, `trending`, `few_round_trips`, `no_ticker`, `invalid_book`, `low_volume`, `wide_spread`, `insufficient_depth`, `risk_news` (security, delisting or outage news), `token_unlock` (at least `max_unlock_pct`), `token_unlock_conflict` (sources disagree) and `token_unlock_unknown_size`. `skipped` lists pairs without 30 days of history or that the core could not supply.

How to read it:

- These are backtests on past candles with instant re-arming and fills at the limit price. They do not predict, and a coin that passed is a candidate to review, not a signal.
- The ticker, depth and instrument state are current even with an older `as_of`. Depth is one snapshot of the best bid and ask.
- `news_checked` and `unlocks_checked` false mean nothing was checked: say so, and never read an empty list as "no risk". Unlocks come only from a calendar the user imported.
- Categories come from OKX for tokenized stocks and commodities, and from short built-in lists for the rest: a memecoin missing from the list is not flagged.

It needs no credentials or account data, and it never places orders.
