# position-sizer

**English** · [Français](README.fr.md)

Estimate a position size and loss at the stop, rounded to the instrument lot.

Supply the entry, stop or ATR, account size, side and lot size. Spot supports long positions. Linear USDT or USDC swaps also require the contract value in base units.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help position-sizer
okx-mcp plugins test position-sizer
```

For local MCP, call `run_plugin` with `id` set to `position-sizer` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/position-sizer && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^position-sizer$'
scripts/build-plugin.sh position-sizer "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
