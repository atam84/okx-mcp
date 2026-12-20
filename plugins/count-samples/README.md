# count-samples

**English** · [Français](README.fr.md)

Count top-level elements in a JSON array. Objects, nulls and nested arrays each count once.

`{"samples":[1,null,[2,3]]}` returns `{"count":3}`. An empty array returns zero. A missing or null array fails validation.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help count-samples
okx-mcp plugins test count-samples
```

For local MCP, call `run_plugin` with `id` set to `count-samples` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/count-samples && go test -race ./... && go vet ./...)
scripts/build-plugin.sh count-samples "$(mktemp -d)"
```

This module uses the [MIT license](LICENSE) of okx-mcp.
