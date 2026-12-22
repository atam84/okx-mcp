# trader-memory-core

**English** · [Français](README.fr.md)

Validate a trading thesis in memory and return its identifier without storing it.

Supply `thesis` with its full `status_history` beginning at `IDEA`. Allowed steps are `IDEA` to `ENTRY_READY` or `INVALIDATED`, `ENTRY_READY` to `ACTIVE` or `INVALIDATED`, then `PARTIALLY_CLOSED`, `CLOSED` or `INVALIDATED`. The last step equals `status`. `thesis_id` follows `th_{ticker}_{type}_{YYYYMMDD}_{4 lowercase hex characters}`, such as `th_BTC_mean_20261201_a3f9`. Include a time zone in timestamps. An error names the first invalid field, such as `thesis.status_history[0].status`. The package embeds the validation schema.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help trader-memory-core
okx-mcp plugins test trader-memory-core
```

For local MCP, call `run_plugin` with `id` set to `trader-memory-core` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/trader-memory-core && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^trader-memory-core$'
scripts/build-plugin.sh trader-memory-core "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package includes the original attribution and terms in `THIRD_PARTY_NOTICES.md`.
