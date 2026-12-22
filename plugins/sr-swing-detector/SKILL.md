# Support/Resistance Swing Detector

Watch detector for the okx-mcp watch service. Add it to a watch entry as `plugin:sr-swing-detector`: at each pass it follows the cycle of okx-trading's strategy F on the entry's pair. Above the 7-day average it buys near the support, below it sells near the resistance. It reports the entry to place, when that entry must move, and when the entry, the take profit or the stop is touched.

Parameters (`watch.params`, all optional): `window_h` (1 to 12 or 24 to 168, default 24), `target_pct` (default 2) or `target` in price units, `entry_zone_pct` (25), `trend_days` (7), `stop_buffer_pct` (3), `mode_band_pct` (0.3), `reprice_pct` (0.3), `reprice_min_h` (1), `direction` (`both`, `up` or `down`), and `trade` to follow an order or a position that already exists: `mode`, `status` (`pending` or `open`), `entry`, and optionally `take_profit` and `stop`.

Events: `swing-entry-due`, `swing-reprice`, `swing-entry`, `swing-exit` and `swing-stop` (action); `swing-start`, `swing-mode`, `swing-idle` and `swing-gap` (info). Each event's data holds the levels, the trade and the hourly and 5-minute indicators, which are context only: they never hold back an event.

A touched level is not a confirmed fill: check the order before acting. The detector sees prices, not the user's orders, balance or budget, and it never places orders. It needs no credentials or account data.
