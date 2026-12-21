# trade-hypothesis-ideator

**English** · [Français](README.fr.md)

Extract evidence from a crypto strategy context and rank supplied hypotheses.

Supply the objective, strategy and market context, and constraints. Omit `hypotheses` for extraction alone or supply one to five cards with six scores from 1 to 5. Ties keep their input order. `help` lists every card field with its type. `priority_score` is optional: the plugin recomputes it. An error names the first missing field, such as `hypotheses[0].title`.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help trade-hypothesis-ideator
okx-mcp plugins test trade-hypothesis-ideator
```

For local MCP, call `run_plugin` with `id` set to `trade-hypothesis-ideator` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/trade-hypothesis-ideator && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^trade-hypothesis-ideator$'
scripts/build-plugin.sh trade-hypothesis-ideator "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package includes the original attribution and terms in `THIRD_PARTY_NOTICES.md`.
