# pre-trade-discipline-gate

Supply an ISO date or timestamp in `as_of` and a nonempty `candidates` array. A date alone means the end of that UTC day. Each candidate needs a `symbol`. For an actionable `order_intent` such as `ENTRY_READY`, explicitly confirm `entry_in_written_plan`, `stop_predefined` and `size_within_plan`. For a buy that closes an executed Spot sale, pass the sale's OKX order ID in `closes` instead of confirming `stop_predefined`; never invent it. Supply `planned_risk_dollars` and `actual_risk_dollars` in the same currency as decimal strings to preserve precision.

A missing confirmation or risk overrun results in `NO_GO`. To reach `GO`, also supply `market_regime` (the crypto-regime-analyzer result with `as_of`, the RFC 3339 time of its inputs, at most 24 hours old, zone `RISK_ON` or `NEUTRAL`) and `circuit_breaker` (the drawdown-circuit-breaker result with `TRADING_ALLOWED` and `as_of_date` equal to the evaluation's UTC day). Otherwise a compliant actionable candidate remains at `REVIEW_REQUIRED`, and `COOLDOWN` or `HALTED` gives `NO_GO`. A watchlist alone yields `NO_ACTIONABLE_ORDERS`. The checklist cannot authorize an order.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help pre-trade-discipline-gate
okx-mcp plugins test pre-trade-discipline-gate
```

For local MCP, call `run_plugin` with `id` set to `pre-trade-discipline-gate` and the input object in `data`. Treat the result as advisory. Never send secrets.
