# pre-trade-discipline-gate

Supply an ISO date or timestamp in `as_of` and a nonempty `candidates` array. A date alone means the end of that UTC day. Each candidate needs a `symbol`. For an actionable `order_intent` such as `ENTRY_READY`, explicitly confirm `entry_in_written_plan`, `stop_predefined` and `size_within_plan`. Supply `planned_risk_dollars` and `actual_risk_dollars` in the same currency as decimal strings to preserve precision.

A missing confirmation or risk overrun results in `NO_GO`. Without the external reports, an otherwise compliant actionable candidate remains at `REVIEW_REQUIRED`. A watchlist alone yields `NO_ACTIONABLE_ORDERS`. The checklist cannot authorize an order.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help pre-trade-discipline-gate
okx-mcp plugins test pre-trade-discipline-gate
```

For local MCP, call `run_plugin` with `id` set to `pre-trade-discipline-gate` and the input object in `data`. Treat the result as advisory. Never send secrets.
