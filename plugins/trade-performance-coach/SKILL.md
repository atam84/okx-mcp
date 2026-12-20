# trade-performance-coach

Supply a `record` with a `trade_id` or `review_id`. Optional sections include `planned`, `actual`, `risk_plan`, `monthly`, `journal`, `postmortem` and `summary`. Use booleans for adherence flags, R units for risk and a common currency for prices. Keep `LONG` or `SHORT` directions consistent. Decimal strings are accepted.

Each warning deducts 15 points from its category and each critical finding deducts 30. Verdicts range from `OK` to `COOL_DOWN` based on severity and consecutive losses. Treat journal patterns as hypotheses and review any proposed rules with the user. The plugin leaves the journal, rules and account unchanged.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help trade-performance-coach
okx-mcp plugins test trade-performance-coach
```

For local MCP, call `run_plugin` with `id` set to `trade-performance-coach` and the input object in `data`. Treat the result as advisory. Never send secrets.
