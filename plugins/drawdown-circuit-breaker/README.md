# drawdown-circuit-breaker

**English** · [Français](README.fr.md)

Calculate realized losses, losing streaks and a suggested pause from a supplied trading history.

Supply `account_size`, an explicit `as_of` date and `theses` with distinct identifiers and status histories. Day boundaries use UTC. The result cannot pause the server.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help drawdown-circuit-breaker
okx-mcp plugins test drawdown-circuit-breaker
```

For local MCP, call `run_plugin` with `id` set to `drawdown-circuit-breaker` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/drawdown-circuit-breaker && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^drawdown-circuit-breaker$'
scripts/build-plugin.sh drawdown-circuit-breaker "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
