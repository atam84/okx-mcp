# crypto-regime-analyzer

**English** · [Français](README.fr.md)

Combine the available component scores into a market regime, coverage measure and zone.

Score the available market components from 0 to 100 and include `data_available` for each. Coverage matters when some components are missing.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help crypto-regime-analyzer
okx-mcp plugins test crypto-regime-analyzer
```

For local MCP, call `run_plugin` with `id` set to `crypto-regime-analyzer` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/crypto-regime-analyzer && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^crypto-regime-analyzer$'
scripts/build-plugin.sh crypto-regime-analyzer "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
