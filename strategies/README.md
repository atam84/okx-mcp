# Strategy research and validation

**English** · [Français](README.fr.md)

The English agent guides and reference material in this directory originated in [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills) at revision `163ceb4`. The [original MIT notice](../THIRD_PARTY_NOTICES.md) is preserved. See also the [analysis catalog](../README.md#analysis-catalog).

Each calculation runs in a separate Go executable after local approval. In [RO and RW](../README.md#ro-and-rw-modes), `list_skills` gives the input contract and an example. Check `list_plugins` for the enabled version and call `run_skill` with `name` and `data`. Results are advisory. The server never executes these Markdown files. Historical workflows outside the catalog, including standalone collectors and file management, are archived.

| Agent guide | Offline calculation | Go package |
|---|---|---|
| [backtest-expert](backtest-expert/SKILL.md) | Evaluation scores, red flags and verdict after trading costs. | [v1.0.0](../plugins/backtest-expert/README.md) |
| [residual-edge-analyzer](residual-edge-analyzer/SKILL.md) | OLS coefficients and residual diagnostics. | [v1.0.0](../plugins/residual-edge-analyzer/README.md) |
| [strategy-pivot-designer](strategy-pivot-designer/SKILL.md) | Stagnation triggers and pivot recommendation. | [v1.0.0](../plugins/strategy-pivot-designer/README.md) |
| [trade-hypothesis-ideator](trade-hypothesis-ideator/SKILL.md) | Extracted evidence and, when supplied, ranked hypothesis cards. | [v1.0.0](../plugins/trade-hypothesis-ideator/README.md) |

From the repository root, test one module and replay its JSON cases.

```sh
(cd plugins/backtest-expert && go test ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^backtest-expert$'
```

[Create a skill](../README.md#create-a-skill) · [Develop a Go plugin](../README.md#create-a-go-plugin)
