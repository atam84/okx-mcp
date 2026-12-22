---
name: plan-builder
description: Build the plan object that okx-mcp requires for a new entry, with the server's own loss estimate. Cuts an entry to fit the risk cap. Never sends an order.
---

# Risk plan builder

Use `get_plugin_schema` for `plan-builder` and call `run_plugin` only after local approval. Read `lot_size`, `tick_size` and, for swaps, the contract value with `get_instrument`. Start `cost_bps` from `get_fee_rates` `round_trip_taker_bps` plus the expected spread and slippage, and pass the server's `-max-risk-usdt` as `max_risk_usdt`.

For `entry`, `invalidation_price` is the stop-loss trigger you will attach. For `exit_buy`, a buy-back without a stop, the plugin estimates the invalidation `exit_buy_distance_pct` below the price. An entry above the cap is reduced to fit it, never split; a buy-back above the cap gets `NO_PLAN`.

Show the user the size, value, estimated loss and plan, and get explicit approval before any order. Pass the plan unchanged with the same size and price. `NO_PLAN` means do not place the order. The plugin never contacts OKX.

```json
{"kind":"entry","instrument":"SOL-USDT","price":"125.40","size":"1.5","lot_size":"0.0001","tick_size":"0.01","invalidation_price":"121.00","reason":"Breakout retest with a stop under the range"}
```
