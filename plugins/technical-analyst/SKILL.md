# technical-analyst

Supply `direction` (`CROWDED_LONG` or `CROWDED_SHORT`), `as_of` and `daily_bars`. Use YYYY-MM-DD dates and one record per past session. Include consistent positive numeric prices for `open`, `high`, `low` and `close`. Optional `volume` must be nonnegative. Use a consistent session calendar. Weeks begin on Monday. The calculation excludes the week containing `as_of` and all later weeks.

Provide at least 30 consecutive completed weeks ending on the previous Sunday. The analysis examines the last four weeks against prior 13-week and 52-week windows. Only strict breaks count. A new extreme close after the last reversal prevents confirmation. Swing levels use five-week pivots or, when unavailable, the extremes of the last 13 weeks.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help technical-analyst
okx-mcp plugins test technical-analyst
```

For local MCP, call `run_plugin` with `id` set to `technical-analyst` and the input object in `data`. Treat the result as advisory. Never send secrets.
