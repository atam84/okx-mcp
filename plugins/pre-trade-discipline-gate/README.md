# pre-trade-discipline-gate

**English** · [Français](README.fr.md)

Check a list of proposed trades and return findings for each candidate and an overall decision.

Supply nonempty `candidates` and an `as_of` date. Use decimal strings for risk amounts. An actionable candidate reaches `GO` only with both reports: `market_regime`, the crypto-regime-analyzer result with the RFC 3339 `as_of` time of its inputs (`RISK_ON` or `NEUTRAL`, at most 24 hours old), and `circuit_breaker`, the drawdown-circuit-breaker result for the same UTC day (`TRADING_ALLOWED`). A stale, defensive or missing report keeps `REVIEW_REQUIRED`. `COOLDOWN` or `HALTED` gives `NO_GO`. An entry without a predefined stop stays `NO_GO`, unless it is a buy that closes an executed Spot sale and names the sale's OKX order ID in `closes`, as okx-mcp `place_order` accepts it: `closes` then replaces `stop_predefined`, the other checks still apply, and a malformed ID gives `NO_GO`. `GO` is advisory: orders still pass the server's own checks.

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

This plugin uses the [project’s MIT license](LICENSE). The package includes the original attribution and terms in `THIRD_PARTY_NOTICES.md`.
