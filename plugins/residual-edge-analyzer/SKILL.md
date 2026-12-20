# residual-edge-analyzer

Align `strategy_returns` and `factor_columns` by date in the same units. Supply one column per factor and one distinct name per column in `factor_names`. Use one to ten factors and more observations than coefficients, including the intercept. Exclude constant and collinear columns.

Active returns subtract the portion explained by the factors. Residuals also subtract the intercept. The fit describes the supplied sample. Check dates, costs and whether each data point was available at the time of the decision.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help residual-edge-analyzer
okx-mcp plugins test residual-edge-analyzer
```

For local MCP, call `run_plugin` with `id` set to `residual-edge-analyzer` and the input object in `data`. Treat the result as advisory. Never send secrets.
