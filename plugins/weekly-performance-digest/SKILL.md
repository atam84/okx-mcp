# weekly-performance-digest

Select the week before calling the plugin. Supply one row per closed trade in `theses`. Include cumulative realized profit or loss in `outcome.pnl_dollars`, including partial exits. If supplied, `status` must be `CLOSED`. ISO dates without a time zone use UTC. The plugin sums returns in percentage points and reports a JSON `null` total if any percentage is missing.

For multiple currencies, use `summary.by_currency`. The `MIXED` headline amounts, expectancy and profit factor combine raw figures without conversion. Set `outcome.pnl_currency` explicitly to avoid relying on inferred currency or the USD fallback.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help weekly-performance-digest
okx-mcp plugins test weekly-performance-digest
```

For local MCP, call `run_plugin` with `id` set to `weekly-performance-digest` and the input object in `data`. Treat the result as advisory. Never send secrets.
