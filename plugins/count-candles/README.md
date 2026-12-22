# count-candles

**English** · [Français](README.fr.md)

Example of a plugin fed with public market data by the core. It declares [`data_requests`](../../README.md#market-data-for-plugins) in its manifest and counts the instruments and confirmed candles it received.

`{"instruments":["BTC-USDT"],"days":2}` returns, for example, `{"as_of":"…","days":2,"instruments":1,"unavailable":0,"candles":48,"series":[{"timeframe":"1h","candles":48,"missing":0,"fetched":48}]}`. `fetched` counts the candles the core downloaded from OKX for this call; 0 means the local data store already held them.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.1.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It reads no key, account or network itself: the core collects hourly candles from its local data store and OKX's public endpoints, then writes them to the plugin's private directory.

Its input holds only the reserved fields: `instruments`, `top` (by default the 50 most traded live USDT pairs), `days` (60 by default, 90 at most), `as_of` and `offline`.

```sh
okx-mcp plugins help count-candles
okx-mcp plugins test count-candles
echo '{"top":50,"days":60}' | okx-mcp plugins run count-candles -input -
```

For local MCP, call `run_plugin` with `id` set to `count-candles` and the reserved fields in `data`. A first run downloads the missing candles. Later runs read the store and only fetch what has closed since.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/count-candles && go test -race ./... && go vet ./...)
scripts/build-plugin.sh count-candles "$(mktemp -d)"
```

This module uses the [MIT license](LICENSE) of okx-mcp.
