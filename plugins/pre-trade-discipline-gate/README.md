# pre-trade-discipline-gate

**English** · [Français](README.fr.md)

Check a list of proposed trades and return findings for each candidate and an overall decision.

Supply nonempty `candidates` and an `as_of` date. Use decimal strings for risk amounts. Actionable candidates cannot receive `GO` without the external reports.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help pre-trade-discipline-gate
okx-mcp plugins test pre-trade-discipline-gate
```

For local MCP, call `run_plugin` with `id` set to `pre-trade-discipline-gate` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/pre-trade-discipline-gate && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^pre-trade-discipline-gate$'
scripts/build-plugin.sh pre-trade-discipline-gate "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package retains the original TraderMonty copyright notice alongside the notice for the Go port.
