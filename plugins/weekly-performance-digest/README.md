# weekly-performance-digest

**English** · [Français](README.fr.md)

Summarize a week of closed trades by currency, holding period and risk multiple.

Select the week before calling the plugin. Supply one row per closure with cumulative `outcome.pnl_dollars`. For `MIXED`, read `by_currency` because totals use unconverted amounts.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help weekly-performance-digest
okx-mcp plugins test weekly-performance-digest
```

For local MCP, call `run_plugin` with `id` set to `weekly-performance-digest` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/weekly-performance-digest && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^weekly-performance-digest$'
scripts/build-plugin.sh weekly-performance-digest "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
