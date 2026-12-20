# strategy-pivot-designer

Group successive `backtest-expert` results for one strategy under `history.iterations`, ordered from oldest to newest. Put each result in `eval` and supply `history.strategy_id`. Optional iteration numbers must increase strictly. Timestamps must include a time zone and cannot move backward.

The analysis reuses the evaluation's modeled costs. It can check tail risk after one run, costs and overfitting after two, and a plateau after three. A `NOT_EVALUABLE` decision can require review. From the second run onward, a missing profit factor also requires review unless its status is `NO_LOSSES`.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help strategy-pivot-designer
okx-mcp plugins test strategy-pivot-designer
```

For local MCP, call `run_plugin` with `id` set to `strategy-pivot-designer` and the input object in `data`. Treat the result as advisory. Never send secrets.
