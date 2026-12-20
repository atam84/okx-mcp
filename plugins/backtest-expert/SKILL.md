# backtest-expert

Evaluate a completed crypto backtest using `market` set to `crypto-spot` or `crypto-perp`. Enter rates in percentage points and the average loss as a positive magnitude. The default model charges 0.10% per side for Spot or 0.05% for perpetuals, plus 0.05% slippage per side. For perpetuals, supply `avg_holding_hours`. The default funding cost is 0.01% per eight hours.

Set `costs_included` to `true` for net results. The 1.5x and 2x stress scenarios then deduct only the additional cost. The model counts as a slippage test. Review the assumptions, alerts and blocking reasons alongside the score. The `Deploy` verdict is a score label and performs no deployment.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help backtest-expert
okx-mcp plugins test backtest-expert
```

For local MCP, call `run_plugin` with `id` set to `backtest-expert` and the input object in `data`. Treat the result as advisory. Never send secrets.
