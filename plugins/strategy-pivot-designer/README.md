# strategy-pivot-designer

**English** · [Français](README.fr.md)

Detect plateaus, weak cost resilience and risk signals across consecutive backtests.

Provide a `history` for one `strategy_id` with chronological `iterations`. Put the `backtest-expert` result in each `eval`. A missing profit factor can require review from the second run onward.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help strategy-pivot-designer
okx-mcp plugins test strategy-pivot-designer
```

For local MCP, call `run_plugin` with `id` set to `strategy-pivot-designer` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/strategy-pivot-designer && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^strategy-pivot-designer$'
scripts/build-plugin.sh strategy-pivot-designer "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
