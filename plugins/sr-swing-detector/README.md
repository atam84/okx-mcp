# sr-swing-detector

**English** · [Français](README.fr.md)

Detector plugin for the [watch list](../../README.md#detector-plugins). It declares the capabilities `watch-detector` and `watch-indicators`: the watch service runs it at each pass of an entry that names it, `plugin:sr-swing-detector`, and gives it the pair's candles, their [indicators](../../README.md#stored-indicators), the entry's parameters and the state it returned last time.

It follows one trade at a time, with the levels of okx-trading's strategy F (`sr_levels` in `watch.py`):

- **Mode.** UP when the price is above the mean of the last 168 closed hours, DOWN below. It changes only once the price crosses that average by 0.3 %.
- **Entry.** UP buys a quarter of the range above the support, DOWN sells a quarter below the resistance. The range is that of the last 24 hours, the one in progress included, or of another window.
- **Exits.** The take profit is 2 % from the entry. The stop is 3 % beyond the weekly support (UP) or resistance (DOWN), or beyond the entry when it is further out. Both are fixed once the entry is touched.
- **Resting entry.** After an hour, an entry whose level moved by more than 0.3 % must be moved, and one on the wrong side of the trend must be replaced.

It reads the closed 5-minute candles it has not read yet: an event comes at most five minutes plus the pass interval after the touch. Leave real stops on OKX.

| Parameter | Default | Meaning |
|---|---|---|
| `window_h` | 24 | range window in hours: 24 to 168 on hourly candles, 1 to 12 on 5-minute ones |
| `target_pct` or `target` | 2 % | take profit, in percent of the entry or in price units |
| `entry_zone_pct` | 25 | where the entry rests in the range |
| `trend_days` | 7 | days of the average and of the weekly levels, 1 to 10 |
| `stop_buffer_pct` | 3 | stop beyond the weekly level |
| `mode_band_pct` | 0.3 | band around the average |
| `reprice_pct`, `reprice_min_h` | 0.3, 1 | when a resting entry must move |
| `direction` | `both` | `down` keeps sell-first entries only, as in a bear market; `up` buy-first ones |
| `trade` | none | an existing order or position to follow: `mode`, `status` (`pending` or `open`), `entry`, and optionally `take_profit` and `stop` |

| Event | Severity | When |
|---|---|---|
| `swing-entry-due` | action | no trade: the entry to place, with its take profit and stop |
| `swing-reprice` | action | the resting entry must move, change side or be canceled |
| `swing-entry` | action | the entry was touched |
| `swing-exit`, `swing-stop` | action | the take profit or the stop was touched |
| `swing-start`, `swing-idle` | info | a given trade is followed; no entry in the allowed direction |
| `swing-mode` | info | the trend turned while a trade is open: it keeps its exits |
| `swing-gap` | info | candles were missing since the last pass |

The hourly RSI, MACD and volume end the messages, and the data hold every indicator. They are context: no event depends on them. Check on history that a filter helps before adding one.

The detector knows prices, not orders. A touched level may not be a fill, and it ignores the user's balance, budget and rules, such as a pause or a lock sell. It places no order.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.4.0-beta`, the first core with indicators, inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md). It reads no key, account or network. A pair needs 7 days of hourly candles.

```sh
okx-mcp plugins enable sr-swing-detector
okx-mcp watch add SOL-USDT -id sol-swing -detectors plugin:sr-swing-detector \
  -params '{"sr-swing-detector":{"target_pct":2,"direction":"down"}}'
okx-mcp watch once
okx-mcp plugins test sr-swing-detector
```

To follow a real order, give it in `trade` and replace the entry with `-replace` when the order changes outside the detector's advice.

Through MCP with `-enable-watch-write`, `watch_add` takes `plugin:sr-swing-detector` in `detectors` and the parameters in `plugin_params`.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/sr-swing-detector && go test -race ./... && go vet ./...)
scripts/build-plugin.sh sr-swing-detector "$(mktemp -d)"
```

This module uses the [MIT license](LICENSE) of okx-mcp.
