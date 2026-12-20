# Analysis, risk and journal skills

**English** · [Français](README.fr.md)

The English agent guides and reference material in this directory originated in [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills) at revision `163ceb4`. The [original MIT notice](../THIRD_PARTY_NOTICES.md) is preserved. See also the [analysis catalog](../README.md#analysis-catalog).

Each calculation runs in a separate Go executable after local approval. In [RO and RW](../README.md#ro-and-rw-modes), `list_skills` gives the input contract and an example. Check `list_plugins` for the enabled version and call `run_skill` with `name` and `data`. Results are advisory. The server never executes these Markdown files. Historical workflows outside the catalog, including standalone collectors and file management, are archived.

| Agent guide | Offline calculation | Go package |
|---|---|---|
| [crypto-regime-analyzer](crypto-regime-analyzer/SKILL.md) | Composite regime score, coverage and zone. | [v1.0.0](../plugins/crypto-regime-analyzer/README.md) |
| [drawdown-circuit-breaker](drawdown-circuit-breaker/SKILL.md) | Losses, streaks and suspension recommendation. Advisory only. | [v1.0.0](../plugins/drawdown-circuit-breaker/README.md) |
| [position-sizer](position-sizer/SKILL.md) | Rounded crypto size and risk estimates. | [v1.0.0](../plugins/position-sizer/README.md) |
| [pre-trade-discipline-gate](pre-trade-discipline-gate/SKILL.md) | Checklist per candidate and overall_decision. Does not authorize orders. | [v1.0.0](../plugins/pre-trade-discipline-gate/README.md) |
| [signal-postmortem](signal-postmortem/SKILL.md) | Accuracy and direction-adjusted returns grouped by source skill. | [v1.0.0](../plugins/signal-postmortem/README.md) |
| [technical-analyst](technical-analyst/SKILL.md) | Weekly price-action verdict, confidence and swing levels or insufficient data. | [v1.0.0](../plugins/technical-analyst/README.md) |
| [trade-performance-coach](trade-performance-coach/SKILL.md) | Process review, verdict and next-session rules. | [v1.0.0](../plugins/trade-performance-coach/README.md) |
| [trader-memory-core](trader-memory-core/SKILL.md) | Validation result and thesis_id. Never stores a thesis. | [v1.0.0](../plugins/trader-memory-core/README.md) |
| [weekly-performance-digest](weekly-performance-digest/SKILL.md) | Trade counts, realized P&L and weekly performance metrics. | [v1.0.0](../plugins/weekly-performance-digest/README.md) |

From the repository root, test one module and replay its JSON cases.

```sh
(cd plugins/crypto-regime-analyzer && go test ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^crypto-regime-analyzer$'
```

[Create a skill](../README.md#create-a-skill) · [Develop a Go plugin](../README.md#create-a-go-plugin)
