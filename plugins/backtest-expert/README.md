# backtest-expert

**English** · [Français](README.fr.md)

Score a crypto backtest across five dimensions and stress its trading costs.

Use `crypto-spot` or `crypto-perp`, rates in percentage points and positive loss magnitudes. Include `avg_holding_hours` for perpetuals. Set `costs_included` for net results. `years_tested` accepts fractions: 179 days is about `0.49`. With `slippage_tested` false, Execution Realism scores 0 and the decision is at best `VALIDATION_REQUIRED`. Below 5 years the decision is also capped there. A verdict never starts trading.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help backtest-expert
okx-mcp plugins test backtest-expert
```

For local MCP, call `run_plugin` with `id` set to `backtest-expert` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/backtest-expert && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^backtest-expert$'
scripts/build-plugin.sh backtest-expert "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package includes the original attribution and terms in `THIRD_PARTY_NOTICES.md`.
