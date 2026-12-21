# trade-performance-coach

**English** · [Français](README.fr.md)

Compare a recorded trade with its plan and suggest rules for the next session.

Include `trade_id` or `review_id` in `record`. The optional `planned`, `actual` and `risk_plan` objects provide context. Express `risk_r` in risk units. The rule to keep the current process appears only with `overall_verdict` `OK`. Another verdict without a matching rule asks you to journal how each finding will be prevented.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.0.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It processes one JSON request offline in either RO or RW mode. It needs no credentials or account access and sends no orders.

After installation, inspect the schemas and example with `help`. The `test` command runs the example and requires prior local approval.

```sh
okx-mcp plugins help trade-performance-coach
okx-mcp plugins test trade-performance-coach
```

For local MCP, call `run_plugin` with `id` set to `trade-performance-coach` and the input object in `data`. The result is advisory.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/trade-performance-coach && go test -race ./... && go vet ./...)
go test -count=1 ./internal/mcpserver -run '^TestSkillReferenceGo$/^trade-performance-coach$'
scripts/build-plugin.sh trade-performance-coach "$(mktemp -d)"
```

This plugin uses the [project’s MIT license](LICENSE). The package includes the original attribution and terms in `THIRD_PARTY_NOTICES.md`.
