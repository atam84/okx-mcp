# crypto-regime-analyzer

Use `components` to classify market conditions from supplied scores. Set `data_available` to a boolean for each component. When it is true, provide a numeric `score` from 0 to 100. The original weights are 25% for `btc_trend`, 20% for `alt_breadth`, 15% each for `dominance`, `funding` and `drawdown_vol`, and 10% for `momentum_thrust`.

If fewer than four components are available or they cover less than 65% of the original weight, the zone is `UNKNOWN` and the score is `null`. Otherwise the plugin normalizes the available weights and rounds the weighted mean to one decimal place, with ties to even. Scores of 80 or more yield `RISK_ON`, scores from 40 to below 80 yield `NEUTRAL`, and lower scores yield `RISK_OFF`. Displayed weights use four decimal places.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help crypto-regime-analyzer
okx-mcp plugins test crypto-regime-analyzer
```

For local MCP, call `run_plugin` with `id` set to `crypto-regime-analyzer` and the input object in `data`. Treat the result as advisory. Never send secrets.
