# technical-analyst

**English** · [Français](README.fr.md)

Aggregate daily bars into completed ISO weeks and evaluate weekly price reversals and swing levels.

Supply `daily_bars`, `as_of` and `CROWDED_LONG` or `CROWDED_SHORT` as the direction. The analysis needs at least 30 consecutive completed weeks ending on the previous Sunday.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help technical-analyst
okx-mcp plugins test technical-analyst
```

For local MCP, call `run_plugin` with `id` set to `technical-analyst` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/technical-analyst && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^technical-analyst$'
scripts/build-plugin.sh technical-analyst "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
