# Changelog

## Unreleased

### 1.2.0-beta source changes

- Correct the journal rule in the `order journal unavailable` message, the READMEs and `AI_README-eng.md`. On Spot every buy waits for the journal, a `closes` buy-back and a stop-buy included; `close_position`, not a `closes` buy, goes through with reductions, `place_tp_sl`, cash Spot sells and cancels. State that `value import` needs the stored API key (Read is enough) to identify the account, as every `value` action but `report -offline` (DOC-AI).
- Fix the order journal showing a single trigger for a TP/SL pair: an OCO kept only its stop, and the take-profit price was lost. The journal now stores both legs (trigger and order price) of a TP/SL or OCO algo order, and the TP/SL attached to a regular order, from the tools and from the OKX sync; `get_order_journal` shows `take_profit_trigger` and `stop_loss_trigger` with their order prices, and `reconcile_orders` accepts and compares both triggers of an algo order. `trigger_price` is unchanged (B11).

### 1.1.0-beta source changes

- The core moves to 1.1.0-beta for the local data store, the order journal and the value history. The 18 Go plugins and the Claude Code plugin keep their versions (V02).
- Keep public candles in a local SQLite data store, one file per environment (`live.db`, `demo.db`, set by `-data-dir` or `OKX_DATA_DIR`). The candle tools read it first and ask OKX only for missing closed candles, reported in `fetched_candles`. Stored candles never change: a different value from OKX is refused and recorded. The JSON candle cache of earlier versions is imported once per series and left in place (P2, PL-15).
- Add `okx-mcp data stats|verify|import|backfill|export|prune|vacuum` to inspect the local data store, find holes and conflicts, import the earlier cache, complete closed public candles without a key, export JSONL or CSV and apply retention (P2, PL-15).
- Add `okx-mcp daemon` and `daemon status`: an optional collector without key or order access that keeps the last 600 closed candles of chosen pairs complete, stores ticker snapshots, syncs public news and applies retention. One daemon runs per store, enforced by a lease; requests are spaced (P2, PL-15).
- Add an optional `tag` (such as `T-ARB-4`) to the order tools and a local order journal in the data store. Each order's intent (tag, plan reason, `closes` link) is written before it is sent, then OKX's answer, amendments and cancellations. OKX receives the tag's letters and digits, cut to 16. If the journal cannot be written, orders that open or add to a position are refused with the reason `journal`; stops, reductions, closes and cancels go through with a note (P3, PL-08).
- Add the read tools `get_order_journal` and `get_strategy_pnl`, and `okx-mcp journal show|sync|pnl|label`. A sync reads open orders, completed orders of the last 3 months (one new signed GET endpoint, `/api/v5/trade/orders-history-archive`), fills and the `closes` ledger. Results by strategy follow okx-trading's `tiers.py` for sell-first round trips and the average cost otherwise. `journal label` tags past orders in the journal only, never on OKX. With `serve -hide-amounts`, these tools and `reconcile_orders` remove quantities, values, fees and results, and keep prices, states and tags (P3, PL-08).
- Add `reconcile_orders` and `okx-mcp reconcile`: compare the orders expected open (the journal's, or a given list or file) with the open orders on OKX. They report missing orders with OKX's final state, unexpected orders, differences of price, size, fill or state, orders opened by an expected one, and recent fills the journal lacks. The CLI exits with an error when anything differs. `fix_journal` (`-fix-journal`) then syncs the local journal; the account never changes and no new endpoint is used (P3, PL-09).
- Add `get_equity_report` and `okx-mcp value report|record|flows|import`: the account's value (Trading, Funding, Simple Earn Flexible) against the money put in, by day or month, split into a market part and a trading part as okx-trading's `track.py`. Snapshots are taken on demand, at most one every 5 minutes. Deposits and withdrawals since the baseline are read with two new signed GET endpoints, `asset/deposit-history` and `asset/withdrawal-history`, keeping only currency, amount, time and state. Detected flows count once accepted with `value flows -accept` on the command line. `value import` reads a baseline, declared deposits and snapshots in the shape of `state.json` (P3, PL-10).
- Feed plugins with public market data (P4, PL-01). A plugin declares `data_requests` in its manifest: the universe, candle timeframes and days, tickers, local news and unlocks. Before it starts, the core collects the data, reading candles from the local data store and asking OKX only for missing ones. It passes the data as a read-only `market.json` in the plugin's private directory, outside the execution lock and deadline. The caller chooses with the reserved input fields `instruments`, `top`, `days`, `as_of` and `offline`. Such a plugin may take up to 60 s, and the Linux CPU limit follows its deadline. The Go SDK adds `plugin.MainMarket` and `plugintest.RunMarket`, and `okx.Instrument` gains `instCategory`. `plugins run` and `plugins test` take `-data-dir`, `-news-db` and `-demo`. The new example plugin `count-candles` 1.0.0-beta counts 50 × 1440 hourly candles from a warm store in about 0.4 s.
- Add a local token unlock calendar (P4, PL-13). `okx-mcp news import-unlocks -file FILE [-source NAME]` imports one source's JSON or CSV. Each event has an asset, a time, and a quantity or a percent of the circulating supply. A new import replaces that source's events in the period it covers. `okx-mcp news unlocks` and the read tool `get_token_unlocks` list unlocks from one day before the start. `checked` is true only when an imported source covers the window. An unlock that another source reports more than 5 % apart, or omits while tracking the asset, is marked `conflict` with the other source; neither version is chosen. Plugins that declare `unlocks` receive them. No unlock feed is fetched: no free public source with clear terms was found.
- Add the `range-scanner` plugin 1.0.0-beta (P4, PL-02). It ranks Spot USDT pairs for range trading on core-supplied data: 1h and 1d candles, tickers, news and unlocks. For each pair it reports swings, trend (change, efficiency ratio, 7- and 50-day averages) and two backtests per step: the USDT-first grid of okx-trading's `grid_scan.py`, ported operation for operation, and strategy T starting from coins. It also reports liquidity at `size_usdt`, as `scan_spot_liquidity` measures it, then a score and `passed` with the reasons: excluded category, downtrend, trending, few round trips, volume, spread, depth, risk news, or a token unlock (large, disputed or of unknown size). On the same candles, the 51 instruments of okx-trading's 21 December grid scan match to floating-point rounding. Output for 100 instruments stays under 1 MiB.

### 1.0.1-beta source changes

- Add opt-in JSON options, a template, key and type validation, and CLI overrides. The Claude Code plugin retains version 1.0.0-beta.
- Group the core and 18 independent plugins into six platform archives. The public asset list has 16 files. Existing releases keep their original structure.
- Add a public news collector, local SQLite history, calendar import, price comparisons, alerts, HTML reports and 11 MCP tools. The three new analysis plugins start at 1.0.0-beta and require individual approval.
- Preserve the previous 13 named skills. News analysis cannot authorize trading.

- Add `okx-mcp risk show` and `okx-mcp risk rebase -confirm` to inspect the drawdown peak and reset it to current equity after a withdrawal. The change is journaled in `risk/rebase.jsonl` and is not available through MCP (S01).
- Mark the binary model of `calculate_spot_profitability` as `illustrative` when its probability, gain or loss uses a default (S03).
- Add 4-hour and UTC daily candles to `get_candles`, the local cache and the Spot indicator and level tools (P1).
- Add the read-only `get_fee_rates` tool. It signs one new endpoint, `GET /api/v5/account/trade-fee`, and returns the account's maker and taker costs in basis points with a round-trip starting value for plan `cost_bps` (P1, PL-11).
- Document a demo server next to the live one, with `examples/clients/live-and-demo.json` (P1, QW-1).
- Record successful signed requests locally and report the last use and estimated inactivity expiry of a Trade key without IP allowlist in `status`, `status -offline` and `check_key_permissions`, with a `key-expiry-soon` warning (P1, QW-3).
- Add the offline `plan-builder` plugin 1.0.0-beta. It builds the entry `plan` with the server's loss estimate, reduces an entry to fit the risk cap and returns `NO_PLAN` otherwise (P1, PL-06).
- Add `1d_okx`, the OKX daily candle closing at 16:00 UTC, next to the UTC-day `1d`, with separate caches and `daily_close_utc` in each daily series and analysis window (P1).
- Accept `closes` instead of `plan` on a Spot buy that closes an executed Spot sell: the server checks the sale on OKX (same pair, executed within 90 days, fee in the quote currency) and bounds the buys closing it by its net proceeds, recorded in a local ledger. The per-order limit and the drawdown block still apply (S02).
- pre-trade-discipline-gate 1.2.0: a buy that closes an executed Spot sale may name it in `closes` instead of confirming `stop_predefined`; the other checks still apply (B04, S02).
- Add `AI_README-eng.md`, a compact English reference of the tools, order controls, plugins and CLI for AI agents, and correct the English count of non-trading tools to 46 (DOC-AI).
- news-impact-analyzer 1.0.1-beta: rebuilt with the shared asset matching of B02, so `assets` now recognizes more than 100 tickers and pair bases (B02).

### Upgrade notes

- Remove `-skills-dir` and its argument from older client configurations. Install and approve the selected Go plugins locally. The 13 catalog names and JSON requests are unchanged.
- Use `go run ./examples/backtest model`, `go run ./examples/backtest dashboard` and `go run ./examples/scalping` for the standalone simulations.
- Keep `LICENSE` and `THIRD_PARTY_NOTICES.md` with the 13 adapted plugin packages.
- Candles now live in `~/.local/share/okx-mcp/data/live.db` (or `demo.db`). The first candle request of each pair and timeframe imports the earlier JSON cache; `~/.cache/okx-mcp/candles` can be removed once every series in use has been read. Before a later schema upgrade okx-mcp keeps a `*.schema-N.bak` copy; restore it to go back to an older binary.
- The order journal and the value history (P3) upgrade the data store to schema 3 and copy the previous file to `live.db.schema-N.bak` (or `demo.db.schema-N.bak`, N the previous schema) first. An older binary refuses schema 3. Orders placed before the upgrade carry no tag: tag them with `okx-mcp journal label`. Import the value baseline and the deposits declared so far with `okx-mcp value import`, compare them with `okx-mcp value flows`, then run `okx-mcp value flows -accept`.
- The journal fix of B11 upgrades the data store to schema 4 (four columns of `journal_orders`) and keeps a `*.schema-3.bak` copy first. Binaries before 1.2.0-beta refuse schema 4: upgrade every okx-mcp that shares the store, MCP servers and daemon. Pending TP/SL and OCO orders get their take-profit at the next journal sync.
- The first unlock import upgrades the news database to schema 3 (tables `unlocks` and `unlock_sources`). News collection alone keeps schema 2. A binary before 1.1.0-beta refuses a news database at schema 3, so upgrade every client that shares it before importing unlocks.

### Build and distribution

- Build all plugins with `scripts/build-all-plugins.sh`. Preview installation with `scripts/install-all-plugins.sh --dry-run` or select one ID with `plugins install ID -from DIR`. Installation leaves plugins disabled.
- Deploy the native core from source with `scripts/deploy.sh`. Preview the target with `--dry-run` and restore the previous executable with `--rollback`.
- Skip CI for changes limited to the project and scripts READMEs, changelog and development tracker. The security workflow remains separate.
- Validate the core, SDK and plugins in GitHub Actions. Include a CycloneDX inventory, SHA-256 checksums and build attestations with tagged releases.
- Add DEB, RPM and portable packages alongside MCPB bundles and plugin ZIPs. Test portable installation and rollback on Linux amd64.
- Use Go 1.27.5 for builds and upgrade golang.org/x/mod to v0.40.0.

### Fixes

- List news from the most recently published event before applying the limit. A single sync gives imported history one availability time, so `latest` and the news MCP tools returned the oldest events (B01).
- Describe `-since-ms` and `since_ms` as the local availability time. Add `published_since_ms` and `published_before_ms` to the news CLI and MCP tools for publication windows and paging (B03).
- Recognize more than 100 news tickers and the requested assets. Assign the base of a pair such as `FIL/USDC`, not its quote currency (B02).
- Name the rejected field in plugin errors. The SDK adds `plugin.Invalid`, the core shows its path and rule, and schema failures give the location and keyword without values. drawdown-circuit-breaker 1.0.1 uses it (B06).
- Order drawdown-circuit-breaker closes with the same timestamp with losses last instead of by ticker, so a simultaneous gain cannot hide a losing streak (B09).
- Read `slippage_tested` in backtest-expert 1.0.1: false scores Execution Realism 0, flags `no_slippage_test` and requires validation, as the original script did. `years_tested` accepts fractions (B05).
- Stop trade-performance-coach 1.0.1 from adding "did not show a rule violation" to a `RULE_VIOLATION` or `REVIEW_REQUIRED` review. A review rule replaces it (B08).
- Document in signal-postmortem 1.0.1 that `false_positive_severe` is a subset of `false_positive`. Counts are unchanged (B10).
- Describe every hypothesis card field in trade-hypothesis-ideator 1.0.1 and make `priority_score` optional. Describe the `thesis_id` format and status order in trader-memory-core 1.0.1. Both name the first invalid field (B07).
- Let pre-trade-discipline-gate 1.1.0 return `GO` when `market_regime` is fresh and `RISK_ON` or `NEUTRAL` and `circuit_breaker` is `TRADING_ALLOWED` for the same UTC day, as the original script did. position-sizer and trade-performance-coach already asked for this `GO` (B04).
- Return errors to the caller when `books -replay` encounters malformed input.
