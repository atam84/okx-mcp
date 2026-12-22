# Tier Ladder Detector

Watch detector for the okx-mcp watch service. Add it to a watch entry as `plugin:tier-ladder-detector`: at each pass it follows a virtual tier ladder on the entry's pair, as okx-trading's `tier_grid.py` trades it, and reports when a tier would be sold one step above the reference, when a sold tier would be bought back one step below its sale, and when the reference trails a fall with nothing waiting.

Parameters (`watch.params`): `step_pct` (0.2 to 50, default 2), `tiers` (1 to 20, default 4), `held_tiers` (tiers held in coins at the start, default all), `ref` (starting reference, default the last price), `stop_pct` (rally stop on a sold tier, default 0: none).

Events: `ladder-start` and `ladder-gap` (info), `tier-sell`, `tier-buyback` and `tier-stop` (action), `ref-trail` (info). Each event's data holds the levels touched and the ladder after the pass: `ref`, `held`, `waiting`, `next_sell`, `next_buyback`.

Example data: one pass where a rise sells a tier at 10.2 and the next candle buys it back at 9.996.

It reads only the candles the watch pass gives it. It needs no credentials or account data, and it never places orders.
