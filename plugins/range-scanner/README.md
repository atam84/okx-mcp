# range-scanner

**English** · [Français](README.fr.md)

Ranks Spot USDT pairs for range trading from public market data supplied by the core through [`data_requests`](../../README.md#market-data-for-plugins). For each pair it reports:

- how much the pair swings;
- its trend;
- two backtests on the period, one starting from USDT and one from coins;
- liquidity at the order size;
- risk news and token unlocks.

It then gives a score, and `passed` or the reasons for rejection.

## What it measures

- **Movement and trend:** average daily range, 30-day volatility, change over the period, efficiency ratio (low means back and forth), price against the 7- and 50-day averages, and grid round trips per day for each step.
- **Starting from USDT (`usdt_start`):** the grid of okx-trading's `grid_scan.py`, operation for operation.
  - A geometric grid of ±35 % around the first open, with the capital split across the slots and the slots above the start bought at once.
  - Instant re-arming, with the path low→high→close for green candles and high→low→close for red ones.
  - On the same candles, its numbers equal `grid_scan.py`'s up to floating-point rounding.
- **Starting from coins (`sell_first`):** strategy T on tiers of coins bought at the first open.
  - Each unsold tier rests a sell at ref×(1+step)^k.
  - A sale sets ref and rests a buy-back of the same quantity one step lower, so the gain stays in USDT.
  - While no tier is sold, the ref follows the price down.
- Both modes report:
  - round trips;
  - the realized gain;
  - the final value per 100 USDT;
  - the edge against holding;
  - the share of time in range.
- **Liquidity:** 24-hour volume, spread, and the smaller side of the best bid and ask against `size_usdt`. This is the same measure as `scan_spot_liquidity`.
- **Flags:**
  - excluded categories: memecoins, tokenized stocks, stablecoins, wrapped assets and commodities;
  - security, delisting or outage news in the local news database;
  - token unlocks from the [imported calendar](../../README.md#token-unlock-calendar).

## Rejection reasons

| Reason | Default rule |
|---|---|
| `excluded_category` | The category is in `exclude` (all five by default) |
| `not_live` | The instrument is not live |
| `downtrend` | Change over the period below −20 % (`max_decline_pct`) |
| `trending` | Efficiency ratio above 0.05 (`max_efficiency_ratio`) |
| `few_round_trips` | Fewer than 1 grid round trip a day at the first step (`min_round_trips_per_day`) |
| `no_ticker`, `invalid_book` | No current ticker, or no valid best bid and ask |
| `low_volume` | 24-hour volume under 3,000,000 USDT (`min_volume_usdt`) |
| `wide_spread` | Spread above 20 bps (`max_spread_bps`) |
| `insufficient_depth` | Best-price depth under 1× `size_usdt` of 50 (`min_level_ratio`) |
| `risk_news` | Security, delisting or outage news in the last 14 days (`risk_news_days`) |
| `token_unlock` | An unlock of at least 1 % of the circulating supply within 14 days (`max_unlock_pct`, `unlock_days`) |
| `token_unlock_conflict`, `token_unlock_unknown_size` | Sources disagree on an unlock, or its size is unknown |

Pairs with less than 30 days of hourly candles, or that the core could not supply, are listed in `skipped`.

## Usage

This standalone Go plugin uses protocol 1.0 and supports okx-mcp from `1.1.0-beta` inclusive to `2.0.0` exclusive. See [VERSION](VERSION) and [SKILL.md](SKILL.md) for every setting.

It reads no key, account or network itself. The core collects 1h and 1d candles, tickers, news and unlocks, then writes them to the plugin's private directory. Its timeout is 60 seconds.

```sh
okx-mcp plugins help range-scanner
okx-mcp plugins test range-scanner
echo '{"top":40,"days":60}' | okx-mcp plugins run range-scanner -input -
echo '{"instruments":["STRK-USDT","HYPE-USDT"],"mode":"sell_first","size_usdt":50}' | okx-mcp plugins run range-scanner -input -
```

For local MCP, call `run_plugin` with `id` set to `range-scanner` and the settings in `data`.

The output stays well under 1 MiB for 100 instruments. These are backtests on past candles. A pair that passes is a candidate to review, not a signal.

## Development

From the repository root with Go 1.26, test and build in a temporary directory without installing the package.

```sh
(cd plugins/range-scanner && go test -race ./... && go vet ./...)
scripts/build-plugin.sh range-scanner "$(mktemp -d)"
```

`testdata/grid_scan_reference.json` holds the output of `grid_scan.py`'s `analyze()` on the synthetic candles of `synthetic_test.go`. To regenerate it:

1. Write the candles with `RANGE_SCANNER_DUMP=FILE go test -run TestDumpSynthetic`.
2. Run the script's functions on them from a copy, with `python3 -I -B`.

This module uses the [MIT license](LICENSE) of okx-mcp.
