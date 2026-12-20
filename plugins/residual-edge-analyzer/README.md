# residual-edge-analyzer

**English** · [Français](README.fr.md)

Estimate factor exposures, residuals and Newey–West standard errors using least squares.

Align `strategy_returns` with one to ten `factor_columns` and distinct `factor_names`. Supply at least two more observations than factors. Constant or collinear factors are rejected.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help residual-edge-analyzer
okx-mcp plugins test residual-edge-analyzer
```

For local MCP, call `run_plugin` with `id` set to `residual-edge-analyzer` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/residual-edge-analyzer && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^residual-edge-analyzer$'
scripts/build-plugin.sh residual-edge-analyzer "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
