# signal-postmortem

Supply previously classified signals whose five-day evaluation period has ended in `postmortems`. Each record needs `source_skill`, `outcome_category`, `predicted_direction` (`LONG` or `SHORT`) and `realized_returns.5d` as a fractional price return. For example, -0.02 means -2%. One incomplete record invalidates the batch. An empty list returns `{"metrics":{}}`.

Precision is the number of true positives divided by the sum of true and false positives. Each severe false positive counts once. Neutral observations and regime mismatches contribute to averages and the overall false-positive share. Precision defaults to zero when there are no decisive outcomes. A `SHORT` signal reverses the sign of the price return. No additional costs are applied.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help signal-postmortem
okx-mcp plugins test signal-postmortem
```

For local MCP, call `run_plugin` with `id` set to `signal-postmortem` and the input object in `data`. Treat the result as advisory. Never send secrets.
