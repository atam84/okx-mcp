# drawdown-circuit-breaker

Supply a positive `account_size`, an `as_of` cutoff (an inclusive YYYY-MM-DD date or ISO timestamp) and `theses`. Each thesis needs a unique `thesis_id`, a `ticker`, a `status` and a `status_history` with event timestamps in `at`. Use the same currency for `realized_pnl` and account size. The calculation excludes future entries. When no realized entries exist and the history is valid, it can infer the closing result from `outcome.pnl_dollars`.

The default inclusive loss thresholds in `config` are 2% per UTC day (`max_daily_loss_pct`), 5% since Monday (`weekly_drawdown_pct`) and 8% since the start of the month (`monthly_drawdown_pct`). Two consecutive losing closes (`losing_streak_n`) trigger a 24-hour pause (`cooldown_hours`). A blocking inconsistency or a breached loss limit takes precedence over the pause. The recommendation does not change trading settings.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help drawdown-circuit-breaker
okx-mcp plugins test drawdown-circuit-breaker
```

For local MCP, call `run_plugin` with `id` set to `drawdown-circuit-breaker` and the input object in `data`. Treat the result as advisory. Never send secrets.
