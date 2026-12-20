# trader-memory-core

Supply a `thesis` matching the manifest schema. Include the identifier, ticker, creation and update times, type, statement, origin, status and full status history starting at `IDEA`. Include seconds and a time zone in each timestamp.

Opening a position requires the `ENTRY_READY` stage. Partial exits can repeat. Closed and invalidated theses cannot reopen. Perpetual contracts may use fractional quantities. Successful validation returns `valid` and `thesis_id`. The plugin never opens referenced paths, checks uniqueness across files or calculates trading results.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help trader-memory-core
okx-mcp plugins test trader-memory-core
```

For local MCP, call `run_plugin` with `id` set to `trader-memory-core` and the input object in `data`. Treat the result as advisory. Never send secrets.
