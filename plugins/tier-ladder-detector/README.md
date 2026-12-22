# tier-ladder-detector

**English** · [Français](README.fr.md)

Detector plugin for the [watch list](../../README.md#detector-plugins). It declares the `watch-detector` capability: the watch service runs it at each pass of an entry that names it, `plugin:tier-ladder-detector`, and gives it the pair's 5-minute and hourly candles, the entry's parameters and the state it returned last time.

It follows a virtual tier ladder as okx-trading's `tier_grid.py` trades it, with the same rules as [`backtest_ladder`](../../README.md#ladder-backtest):

- a held tier is sold one step above the reference, which moves to the sale price;
- a sold tier waits to be bought back one step below its sale; the buy-back moves the reference there;
- with nothing waiting, a fall of one step moves the reference down to the price;
- within a candle the path is open, low, high, close for a rising candle and open, high, low, close otherwise; buy-backs come before sales.

It reads the closed 5-minute candles it has not read yet, so an event comes at most five minutes plus the pass interval after the touch. It places no order: the events tell the agent or the user what the ladder would do.

| Parameter | Default | Meaning |
|---|---|---|
| `step_pct` | 2 | distance between tiers, 0.2 to 50 % |
| `tiers` | 4 | number of tiers, 1 to 20 |
| `held_tiers` | all | tiers held in coins at the start; the others wait in USDT one step below each other |
| `ref` | last price | starting reference |
| `stop_pct` | 0 | buy a sold tier back at market when the price rises this far above its sale; 0 never does |

| Event | Severity | When |
|---|---|---|
| `ladder-start` | info | first pass, or new parameters: the ladder restarts |
| `tier-sell` | action | one or more tiers sold |
| `tier-buyback` | action | one or more tiers bought back |
| `tier-stop` | action | a rally stop bought a tier back |
| `ref-trail` | info | the reference followed a fall, nothing sold or bought |
| `ladder-gap` | info | candles were missing since the last pass |

Each event's data holds the levels touched and the ladder after the pass: `ref`, `held`, `waiting`, `next_sell` and `next_buyback`.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.2.0-beta` inclusive to `2.0.0` exclusive; it runs as a detector from the core that brings plugin detectors. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It reads no key, account or network.

```sh
okx-mcp plugins enable tier-ladder-detector
okx-mcp watch add OP-USDT -id op-ladder -detectors plugin:tier-ladder-detector \
  -params '{"tier-ladder-detector":{"step_pct":2,"tiers":4}}'
okx-mcp watch once
okx-mcp plugins test tier-ladder-detector
```

Through MCP with `-enable-watch-write`, `watch_add` takes `plugin:tier-ladder-detector` in `detectors` and the parameters in `plugin_params`.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/tier-ladder-detector && go test -race ./... && go vet ./...)
scripts/build-plugin.sh tier-ladder-detector "$(mktemp -d)"
```

This module uses the [MIT license](LICENSE) of okx-mcp.
