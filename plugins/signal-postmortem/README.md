# signal-postmortem

**English** · [Français](README.fr.md)

Measure signal accuracy and five-day returns by source, taking the predicted direction into account.

Each item in `postmortems` needs a source, outcome category, predicted direction and `realized_returns.5d` as a fraction. A value of 0.02 means 2%.

`false_positive` counts every false positive, severe ones included. `false_positive_severe` is the subset classified `FALSE_POSITIVE_SEVERE`, so three severe stops give 3 and 3. `false_positive_rate` and `accuracy` use the full `false_positive` count.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help signal-postmortem
okx-mcp plugins test signal-postmortem
```

For local MCP, call `run_plugin` with `id` set to `signal-postmortem` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/signal-postmortem && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^signal-postmortem$'
scripts/build-plugin.sh signal-postmortem "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package includes the original attribution and terms in `THIRD_PARTY_NOTICES.md`.
