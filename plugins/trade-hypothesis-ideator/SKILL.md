# trade-hypothesis-ideator

Set `market` to `crypto`. Supply `objective`, `strategy_context`, `market_context` and both lists in `constraints`. Omit `hypotheses` to extract evidence only. The market structure notes are fixed assumptions inherited from the Python module. Check them against the instrument under study.

To rank one to five supplied cards, include all required fields, including evidence, rejection criteria and six scores from 1 to 5. The plugin recomputes `priority_score` using weights of 25% for evidence strength, 20% for mechanism clarity, 20% for feasibility, 15% for expected payoff, 10% for novelty and 10% for test efficiency. Tied cards retain their input order. The plugin neither calls a model nor generates cards.

## Run locally

After installation, check the schemas with `help`. Run `test` only after local approval to execute the example with fictional data.

```sh
okx-mcp plugins help trade-hypothesis-ideator
okx-mcp plugins test trade-hypothesis-ideator
```

For local MCP, call `run_plugin` with `id` set to `trade-hypothesis-ideator` and the input object in `data`. Treat the result as advisory. Never send secrets.
