# okx-mcp

[Installation](#1-install) · [Outils MCP](#tools) · [Modules Python](#modules-python-via-mcp) · [Automatisation simulée](#dca-automatisé-en-simulation) · [Compte](#tableau-de-bord-web-local) · [Mobile](#accès-mobile-mcp-sur-réseau-privé) · [Intérêt ouvert](#intérêt-ouvert-des-contrats) · [Financement](#taux-de-financement-des-perpétuels) · [Carnet Spot](#carnet-spot-et-websocket) · [Profondeur et glissement](#profondeur-et-glissement) · [Bougies Spot](#bougies-ohlcv-spot) · [Régime de marché](#régime-de-marché-spot) · [Scanner Spot](#scanner-de-liquidité-spot) · [Rentabilité des cycles Spot](#rentabilité-des-cycles-spot) · [Portefeuille fictif](#portefeuille-fictif-spot) · [Courtier fictif](#courtier-fictif-et-journal-local) · [Risque simulé](#contrôles-de-risque-du-courtier-fictif) · [Backtest](#rejeu-des-stratégies-spot) · [Tableau de bord](#tableau-de-bord-et-alertes-de-simulation) · [Simulation Spot hors ligne](#simulation-spot-hors-ligne) · [Suivi du développement](SUIVI_DEV.md)

A local [MCP](https://modelcontextprotocol.io) server that gives AI clients (Claude Code, Claude Desktop, Codex CLI and other MCP clients) access to your OKX account. It runs on your computer as a single binary for Linux, Windows or macOS, uses `openapi.okx.com` for REST, and connects to `ws.okx.com` or `wspap.okx.com` for public order books on demand.

It reads your **Trading**, **Funding** and **Simple Earn Flexible** balances and values them in USDT. It also reads:

- your **open orders**, including take-profit / stop-loss, trigger and trailing orders
- your **derivatives positions**, with the account's margin ratio
- your **trade history** for the last 3 months
- a **core** (long-term) and **trading** bucket split, with weekly trading P&L

**Trading is off by default.** In that mode the server has no order tools at all and refuses any API key that can trade. With `-enable-trading` it can:

- place individually or in batches, amend and cancel **Spot** and **linear perpetual swap** orders, with optional attached take-profit / stop-loss
- place and cancel take-profit / stop-loss orders on a position or holding
- close positions

Every order is limited to a maximum value you set. The server cannot transfer or withdraw funds or access sub-accounts. Changing isolated swap leverage requires a separate positive `-max-leverage` ceiling in addition to trading access.

## Security model

- **Key permissions are verified, not assumed.** Before using the key, the server calls `GET /api/v5/account/config` and reads its permissions. Any permission it doesn't recognise also blocks the key.
  - **Withdraw** is never accepted, in any mode.
  - **Trade** is accepted only when the server runs with trading enabled. A read-only server holds a read-only key, so even a bug cannot trade.
  - A passing check is cached for 10 minutes for reads. A failing check is repeated on every call, so a key fixed on OKX works without a restart.
  - **Every order request re-checks the key** with OKX first, never relying on the cache.
- **Fixed REST endpoint allowlist.** The REST client allows 27 method and path combinations on `openapi.okx.com`.
  - **19 reads:** server time, instruments, all tickers and a single ticker, candlestick history, current and historical open interest, funding forecast and rate history, account config, isolated leverage, balance, positions, funding balance, savings balance, order details, open orders, open algo orders and fills history.
  - **7 order writes, all `POST /api/v5/trade/…`:** `order`, `batch-orders`, `amend-order`, `cancel-order`, `order-algo`, `cancel-algos` and `close-position`. The client itself refuses these unless it was built with trading enabled.
  - **1 separately gated setting** via `POST /api/v5/account/set-leverage` for isolated linear swaps only. The client enforces the local ceiling and rejects writes by default.
  - There is no transfer, withdrawal, change of account or position mode, sub-account or Earn purchase/redemption endpoint. A test fails if the list changes.
- New exposure requires a [risk plan](#plan-obligatoire-avant-une-entrée) and a [drawdown check](#blocage-des-entrées-selon-le-drawdown).
- **Per-order value limit.** Every Spot order (buy or sell) and every swap order that can open or add to a position is valued in USDT before it is sent. The value is size × limit price, or the last price for market orders. Orders above `-max-order-usdt` (default 1000) are refused, and so are orders whose value can't be estimated.
  - Orders that can only reduce a position are not limited, so a stop-out is never blocked: reduce-only orders in net mode, sell+long / buy+short in long/short mode, `place_tp_sl` on a position, and `close_position`.
  - The model is told not to split an order to get around the limit.
- **Orders are checked before they are sent.** The server checks the order against:
  - the instrument's lot size, minimum size and tick size
  - the account mode (Spot mode can't trade swaps) and position mode (long/short mode needs `position_side`)
  - the direction of each take-profit and stop-loss against the entry, last or mark price

  Inverse (coin-margined) swaps, expiry futures, options and margin orders are refused for trading; closing an expiry futures position is allowed.
- **No automatic retries of orders.** Each tool call sends at most one write request. Every order carries a `client_order_id` generated by the server, and place/amend requests carry an `expTime` 10 seconds out, so OKX drops a request that arrives late.

  If OKX doesn't answer clearly (a network error or timeout), the tool says the outcome is unknown and tells the model to check with `get_order` before sending anything again. Rejections show OKX's error code and message, for example *Insufficient USDT balance*.
- **Public WebSocket.** Only the public `books` channel is used, over TLS. The connection never loads or sends account credentials. The destination and channel are fixed by the program.
- **Demo trading.** `-demo` uses the `x-simulated-trading: 1` header for REST and a separate demo key for private requests. Public order books use the demo WebSocket host.
- **Secrets stay local.** The API key, secret key and passphrase live in the OS keychain (Windows Credential Manager, macOS Keychain, Linux Secret Service), or in environment variables set by your MCP client's config. Live and demo keys are stored separately.

  Secrets are never written to config files, logs or tool output. For authentication and system errors (OKX codes 50xxx) only the code is kept, so nothing OKX echoes back, such as your IP address, reaches the model.
- **No proxies, no redirects, fixed hosts.** `HTTPS_PROXY` is ignored and redirects are not followed.
- **Rate limits respected.** After HTTP 429 or OKX code 50011/50061, all requests pause for the rate-limit window.
  - Portfolio valuations cache instruments for 1 hour and prices for 15 seconds. Each liquidity scan fetches fresh public lists.
  - Paged history reads are spaced to stay within OKX's limits.

**Privacy:** the AI client sends tool results to its model provider (Anthropic, OpenAI, …), so your holdings leave your machine once you ask about them. If you don't want amounts to leave, turn on **hide amounts**: the model then gets assets, prices and allocation percentages, but no quantities, values or totals. Trading tool results still show the order you asked for.

## 1. Install

Build from source (Go 1.26+; the `go` command downloads the pinned toolchain automatically):

```bash
go build -trimpath -o okx-mcp ./cmd/okx-mcp
```

Or build every platform at once with `scripts/build.sh 0.4.0`, which writes `dist/<os>-<arch>/` and `dist/SHA256SUMS`.

Put the binary on your `PATH`:

- **Linux / macOS:** `install -m 755 okx-mcp ~/.local/bin/`
- **Windows:** copy `okx-mcp.exe` to a folder such as `%LOCALAPPDATA%\Programs\okx-mcp\` and add that folder to your user `PATH`, or use the full path in the client config below.

## 2. Create an API key

For offline tools (`backtest_spot`, `calculate_spot_profitability`, `simulate_spot_portfolio`, `simulate_spot_orders`) or public data (`get_spot_levels`, `get_spot_indicators`, `get_spot_movers`, `get_funding_rate`, `get_open_interest`, `analyze_spot_regime`, `analyze_order_book`, `get_order_book`, `get_candles`, `scan_spot_liquidity`, `get_instrument`, `get_asset_price`), skip to [Connect an AI client](#3-connect-an-ai-client).

```bash
okx-mcp setup          # live account
okx-mcp setup -demo    # demo trading (simulated funds)
```

On OKX, go to **Profile → API keys → Create V5 API key** (for demo trading, switch to Demo trading first and use **Personal center → Demo trading API**):

1. Purpose **API trading**. Choose a **passphrase** and keep it: OKX can't show it again.
2. Permissions: **Read**. Add **Trade** only if the server should place orders. **Never tick Withdraw**: this tool refuses keys that have it.
3. Bind the key to your IP address if you can. OKX expires keys that have Trade permission and no IP after 14 days of inactivity.

`setup` asks for the API key, secret key and passphrase (input hidden), checks the key's permissions with OKX, and saves it in the OS keychain unless it can withdraw. Check the key any time with `okx-mcp status` (it shows whether `serve` and `serve -enable-trading` accept it); remove it with `okx-mcp forget`.

> **Linux** needs a Secret Service (GNOME Keyring or KWallet, present on most desktops). On a headless machine, use the environment variables instead; see [Configuration without the keychain](#configuration-without-the-keychain).

## 3. Connect an AI client

### Claude Code (Linux, Windows, macOS)

Read-only:

```bash
claude mcp add --scope user --transport stdio okx -- okx-mcp serve
```

With trading (the key needs Trade permission):

```bash
claude mcp add --scope user --transport stdio okx -- okx-mcp serve -enable-trading -max-order-usdt 500
```

To try trading with simulated funds first, add `-demo` (with a key stored by `okx-mcp setup -demo`).

Claude Code asks for your approval before each tool call unless you allow the tool permanently. **Don't add the trading tools to your allow list**: that approval is your confirmation of each order.

The plugin in this repository's marketplace installs the read-only server. It expects `okx-mcp` on `PATH` and a key stored with `setup`:

```bash
claude plugin marketplace add <github-owner>/<repo>    # or a local path to this folder
claude plugin install okx@okx-mcp-marketplace
```

### Claude Desktop (Windows, macOS)

Build the extension bundles with `scripts/build.sh 0.4.0 && scripts/package-mcpb.sh 0.4.0`, then open `dist/okx-mcp-0.4.0-windows-amd64.mcpb` (or the build for your platform) in Claude Desktop. Its settings form asks for:

- the **API key**, **secret key** and **passphrase**
- **demo trading**
- **allow Claude to place and cancel orders**
- the **maximum value per order**
- **hide amounts**

Claude Desktop is not available on Linux; use Claude Code there.

### Codex CLI

`~/.codex/config.toml`:

```toml
[mcp_servers.okx]
command = "okx-mcp"
args = ["serve"]     # or ["serve", "-enable-trading", "-max-order-usdt", "500"]
```

### Other MCP clients

Any client that launches local stdio servers works with:

```json
{ "mcpServers": { "okx": { "command": "okx-mcp", "args": ["serve"] } } }
```

**ChatGPT (web and mobile apps)** only connects to *remote* MCP servers over public HTTPS, so it cannot use this local server.

## Tools

### Read (always available)

| Tool | What it returns |
|---|---|
| `get_portfolio` | Every asset across the Trading, Funding and Simple Earn Flexible accounts: quantity per account, USDT price, USDT value, allocation %, sorted by value |
| `get_trading_balances` | Trading account per currency: equity, available, frozen (orders or margin), unrealized derivatives P&L, and OKX's own Spot average cost and unrealized Spot P&L |
| `get_funding_balances` | Funding account, split into available and frozen |
| `get_open_orders` | Open orders across Spot, margin and derivatives. Regular orders: price, size, fill, attached TP/SL. Algo orders: TP/SL, trigger, trailing stop. Each with the USDT value still unfilled and the distance of every price from the market |
| `get_positions` | Derivatives and margin positions: direction, size in contracts and in the base asset, entry/mark/break-even/liquidation price, distance to liquidation, leverage, margin, unrealized and realized P&L, funding fees. Also the account's equity, margin and margin ratio, and the open orders on those instruments |
| `get_trade_history` | Filled trades of the last 3 months for one instrument (`BTC-USDT`, `BTC-USDT-SWAP`) or a whole market (spot, swap, futures, margin, option), newest first, with a summary per instrument: buys and sells, quantities, average prices, fees, derivatives realized P&L |
| `get_order` | One order's current state by `order_id` or `client_order_id` |
| [`get_leverage`](#levier-isolé-des-perpétuels) | Current isolated swap leverage for one position side, environment and ceilings. Requires a verified key. |
| [`list_skills`](#modules-python-via-mcp) | List the 13 Python modules, inputs, example data, outputs and configuration status |
| [`run_skill`](#modules-python-via-mcp) | Run one offline analysis on supplied JSON. Requires a trusted local checkout configured with `-skills-dir` |
| `get_instrument` | Tick size, lot size, minimum size, contract value, max leverage, last/bid/ask price and the minimum order value in USDT (public data; works without a key) |
| [`get_funding_rate`](#taux-de-financement-des-perpétuels) | Public perpetual funding forecast, settlement times, historical forecasts and realized rates. |
| [`get_open_interest`](#intérêt-ouvert-des-contrats) | Public open interest by perpetual swap or dated future, with historical changes in contracts. |
| `get_asset_price` | Current USDT price of one asset (public data; works without a key) |
| [`backtest_spot`](#rejeu-des-stratégies-spot) | Offline chronological strategy replay, net results, execution costs and stress comparison. |
| [`simulate_spot_orders`](#courtier-fictif-et-journal-local) | Replay fictional Spot orders in memory with shared liquidity, latency, partial fills, expiry, fees, portfolio balances and [optional risk controls](#contrôles-de-risque-du-courtier-fictif). No API key or file writes. |
| [`simulate_spot_portfolio`](#portefeuille-fictif-spot) | Offline replay of fictional Spot balances, reserves and realized gains against a passive portfolio with identical external flows. No API key required. |
| [`calculate_spot_profitability`](#rentabilité-des-cycles-spot) | Offline Spot cycle fees, net USDT or base units, break-even prices and a separate expected value based on hypothetical outcomes. No API key required. |
| [`analyze_order_book`](#profondeur-et-glissement) | Simulated buy and sell fills, visible depth, average prices, slippage and spread statistics for a Spot USDT pair. No API key required. |
| [`get_order_book`](#carnet-spot-et-websocket) | Public Spot USDT bids and asks, up to 400 levels per side with sequence checks, UTC timestamps and offline replay. Works without a key. |
| [`analyze_spot_regime`](#régime-de-marché-spot) | Spot regime, hourly EMA20/50, rolling VWAP, BTC context and reasons to abstain from simulated entries. Public candles or offline replay, no API key required. |
| [`get_candles`](#bougies-ohlcv-spot) | Confirmed Spot USDT candles at 1m, 5m and 1h with a common cutoff, gap detection and offline replay. Works without a key. |
| [`get_spot_movers`](#hausses-et-baisses-spot) | Rank Spot USDT gainers and losers over 24 hours with a minimum turnover filter. |
| [`get_spot_indicators`](#indicateurs-techniques-spot) | RSI, EMA, MACD, ATR and Bollinger Bands from consecutive closed Spot candles. |
| [`get_spot_levels`](#supports-et-résistances-spot) | Repeated pivot highs and lows grouped into Spot support and resistance zones, with distance from the last close. |
| [`scan_spot_liquidity`](#scanner-de-liquidité-spot) | One-time Spot USDT screen by 24h quote volume, spread and size available at the best bid and ask. Includes reasons per pair. Works without a key. |
| `check_key_permissions` | What the key may do, whether this server accepts it, and the account and position modes |
| `get_buckets` | The portfolio split into core, trading and unassigned buckets, with the trading bucket's weekly P&L. See [Core and trading buckets](#core-and-trading-buckets) |

### Trading (only with `-enable-trading`)

| Tool | What it does |
|---|---|
| [`set_leverage`](#levier-isolé-des-perpétuels) | Change one isolated linear swap leverage setting. Requires an explicit positive `-max-leverage` and user confirmation. |
| `place_order` | Buy or sell a Spot pair or a linear perpetual swap: market, limit, post-only, FOK or IOC. Sizes are in the base asset for Spot (or the quote asset for a market buy with `size_unit: quote`) and in contracts for swaps. Optional take-profit / stop-loss activates when the order fills. Returns the order's state right after placing it |
| `amend_order` | Change an open order's size (the new total, including what has filled) or limit price |
| `cancel_order` | Cancel an open regular order |
| [`place_trailing_stop`](#stops-suiveurs) | Protect a cash Spot holding or reduce an open linear swap position by a fixed size. |
| [`place_trigger_order`](#ordres-à-déclenchement-indépendants) | Submit a separate Spot or linear swap trigger with a market or limit execution price. |
| [`place_batch_orders`](#ordres-groupés) | Validate 1 to 20 regular orders and report individual outcomes from one batch. |
| `place_tp_sl` | Take-profit and/or stop-loss (one-cancels-the-other when both) that closes part or all of a swap position, or sells a quantity of a Spot holding |
| `cancel_algo_order` | Cancel a take-profit / stop-loss, trigger or trailing order |
| `close_position` | Close a whole perpetual swap or futures position at market, optionally cancelling pending close orders |

The trade mode follows your account mode: Spot orders use `cash` in Spot and Futures mode, and `cross` in Multi-currency and Portfolio margin mode. In those margin modes, OKX may borrow if the account borrows automatically, and the result says so. Swaps use `cross` unless you ask for `isolated`. Spot-mode accounts can't trade swaps; switch to Futures mode on OKX first.

How values are computed:

- Values are **estimates in USDT** (not USD) from OKX's last-traded Spot prices, routed through at most three Spot markets. Stablecoins are never assumed to be worth exactly 1 USDT.
- Trading-account quantities are each currency's **equity**, which includes the margin and unrealized P&L of derivatives positions margined in it. In the margin account modes, a borrowed currency has negative equity and lowers the total.
- Assets with no price route are listed in `unpriced_assets` and left out of the total, and `partial_valuation` is set.
- The maths uses exact rational arithmetic.

**Not read:** Simple Earn products other than Flexible, Staking, structured products, trading bots, copy trading and sub-accounts. If Simple Earn Flexible can't be read (it isn't offered everywhere, nor in demo trading), the portfolio still comes back, with a warning. Every result says what is missing, so the model doesn't present a partial view as your net worth.

**Trade history limits come from OKX.** OKX keeps 3 months of fills: an older start date is moved forward, with a note. A call reads at most 1000 trades (10 pages of 100); if there are more, the result is marked `incomplete`, so ask for a shorter period or one instrument. The list shows at most `limit` trades (default 100, max 500), but the summaries cover every trade found.

## Commands

```
okx-mcp setup [-demo]
okx-mcp status [-demo]
okx-mcp mobile -listen PRIVATE_IP:PORT -cert FILE -key FILE -token-file FILE
okx-mcp serve [-demo] [-enable-trading] [-max-order-usdt N] [-max-leverage N] [-max-drawdown-bps N] [-max-risk-usdt N] [-skills-dir DIR] [-hide-amounts]
okx-mcp snapshot [-format json|csv|both] [-out DIR] [-demo]   # Trading account balances to private files
okx-mcp scan -pairs BTC-USDT,ETH-USDT [-interval 1m] [-count 0] [-demo]
okx-mcp books -instrument BTC-USDT [-demo] [-depth N] [-updates N] [-record FILE | -replay FILE [-analyze-usdt N]]
okx-mcp dashboard -out FILE (-input FILE | -account [-demo]) [-equity FILE] [-alerts FILE]
okx-mcp equity -file FILE [-record [-demo] | -input FILE] [-svg FILE]
okx-mcp archive -file FILE [-market SPOT] [-since YYYY-MM-DD] [-demo] [-show]
okx-mcp alerts -rules FILE -state FILE [-replay FILE | -interval 1m -count N] [-bell]
okx-mcp backtest -input FILE|- [-dashboard FILE]
okx-mcp automate -input FILE [-watch 1m -count N] [-journal FILE]
okx-mcp paper -journal DIR [-input FILE|-]
okx-mcp buckets show
okx-mcp buckets set [-core LIST] [-trading LIST] [-weekly-target USDT] [-restart]
okx-mcp forget [-demo]
okx-mcp version
```

The terminal commands that read the account (`status`, `snapshot`, `buckets set`) accept a key with Trade permission. They are not driven by a model, and their client cannot send orders. Withdraw is still refused.

`snapshot` writes timestamped files that never overwrite earlier ones: the directory must be `0700` and each file is created `0600`.

## Core and trading buckets

Split your holdings into assets you keep for the long term and assets you trade, then follow the trading part week by week:

```bash
okx-mcp buckets set -core BTC,ETH,SOL -trading SUI,ADA,DOT,USDT -weekly-target 100
okx-mcp buckets show
```

Then ask your AI client things like *"how is my trading bucket doing this week?"*; it calls `get_buckets`.

- An asset belongs to one bucket. A list you pass replaces that bucket, and assets you put in it leave the other one. Held assets in neither list are reported as `unassigned`.
- Put stablecoins (USDT, USDC) in the trading list to count them as the trading cash; the report gives their share of the bucket.
- **P&L starts when an asset joins the trading bucket.** `buckets set` records the asset's opening position: its quantity across the Trading, Funding and Simple Earn Flexible accounts, at its USDT price at that moment. An old cost basis then doesn't count against new trading. `-restart` records new openings for every trading asset.
- Realized P&L:
  - uses average cost from the opening, and includes fees
  - is grouped by sell order into weeks starting Monday 00:00 UTC (the last 12 are shown)
  - counts a sale below the average cost as a loss
  - values fees paid in OKB or another asset at today's price
- Only Spot trades against USDT and USDC are read, from the opening onwards: up to 1000 per pair, and only from OKX's last 3 months. If trades are missing, the report is marked `incomplete`.
- Coins that arrive or leave without a trade (Convert, deposits, withdrawals, Earn interest) are shown as `untracked_quantity` and left out of P&L.
- The split is a local file, `buckets.json` in your user config directory (on Linux `~/.config/okx-mcp/`), or `$OKX_BUCKETS_FILE`. It holds position sizes, so it is created `0600` in a `0700` directory. The MCP server only reads it: no tool can change it.

## Configuration without the keychain

When these environment variables are set, they take precedence over the keychain and the flag defaults:

| Variable | Meaning |
|---|---|
| `OKX_API_KEY` | API key |
| `OKX_API_SECRET` | Secret key |
| `OKX_API_PASSPHRASE` | Passphrase chosen when the key was created |
| `OKX_DEMO` | `true` for OKX demo trading (with a demo API key) |
| `OKX_ENABLE_TRADING` | `true` to add the trading tools; the key then needs Trade permission |
| `OKX_MAX_ORDER_USDT` | Per-order value limit in USDT (default 1000) |
| `OKX_HIDE_AMOUNTS` | `true` to hide quantities and values from the model |
| `OKX_BUCKETS_FILE` | Where the core/trading split is kept (default: `buckets.json` in the user config directory) |
| `OKX_BOOKS_DIR` | Most recent verified MCP order book capture per pair and environment. Defaults to `okx-mcp/books` inside the OS user cache directory. |
| `OKX_CANDLES_DIR` | Local archive of public Spot candles. Defaults to `okx-mcp/candles` inside the OS user cache directory. |

Set them in the MCP client's server config (`env` block), not in your shell profile.

## Troubleshooting

| OKX code | Meaning |
|---|---|
| `50101` | The key belongs to the other environment: demo keys need `-demo`, live keys need it off |
| `50102` | Clock skew: the server resyncs automatically; if it persists, check NTP |
| `50105` | Wrong passphrase |
| `50110` | This IP address isn't on the key's IP allowlist |
| `50111` / `50119` | API key invalid or not found: copied incompletely, or deleted |
| `50113` | Signature rejected: the secret key doesn't match the API key |
| `50120` | The key lacks the permission (Trade, for orders) |
| `50011` / HTTP 429 | Rate limited: the server pauses for the rate-limit window |
| `51008`, `51131` | Insufficient balance for the order |
| `51121` | Size isn't a multiple of the lot size (see `get_instrument`) |

If a tool says *"refusing to read account data"* or *"refusing to trade"*, the key's permissions don't match the server's mode. Run `okx-mcp status` to see what each mode accepts, then change the key on OKX or the server's flags.

## Stops suiveurs

L’outil optionnel `place_trailing_stop` utilise un [ordre algorithmique OKX](https://www.okx.com/docs-v5/en/#order-book-trading-algo-trading-post-place-algo-order).
Après confirmation explicite, renseignez `instrument` et `size`, puis choisissez un seul écart.

- `callback_ratio` est une fraction positive inférieure à 1. La valeur `0.02` représente 2 %.
- `callback_spread` est un écart de prix positif aligné sur le pas du marché.

Sans `activation_price`, le suivi commence immédiatement. Pour différer le suivi, le serveur
exige un prix supérieur au dernier cours pour une vente, inférieur pour un achat.
En Spot au comptant, la taille est une quantité de base à vendre. Le plafond en USDT utilise
le prix d’activation ou le dernier cours. Le montant final peut différer de cette estimation.

Sur un perpétuel linéaire, la taille fixe en contrats ne doit pas dépasser la position ouverte.
`position_side` et `margin_mode` permettent de la sélectionner. Le serveur déduit le sens de fermeture.
`algo_id` permet de retrouver l’ordre avec `get_open_orders` et de l’annuler avec `cancel_algo_order`.
L’accusé de réception ne confirme aucune exécution.

## Ordres à déclenchement indépendants

`place_trigger_order` crée un [ordre algorithmique indépendant](https://www.okx.com/docs-v5/en/#order-book-trading-algo-trading-post-place-algo-order)
avec `instrument`, `side`, `size`, `trigger_price` et `order_price`. Ce dernier champ doit indiquer
une limite positive ou le mot `market`. L’outil ne place aucun ordre parent.

En Spot, la source du seuil est `last`. Pour un achat Spot au marché, fournissez explicitement
`size_unit` égal à `quote` et le montant à dépenser en devise de cotation. Les autres ordres Spot
utilisent la quantité de base. Sur perpétuel linéaire, la taille compte les contrats. Les mêmes
règles de position et de réduction que pour `place_order` s’appliquent. La source
`trigger_price_type` peut aussi être `mark` ou `index`.

Le serveur vérifie le plafond sur la limite ou le cours courant, puis sur la valeur au seuil
en retenant le plus haut des deux prix pour un ordre limité. L’acceptation du déclencheur
ne garantit ni le prix ni l’exécution. Vérifiez l’état avec `get_open_orders`.

## Ordres groupés

Après confirmation du lot, `place_batch_orders` accepte une liste `orders` de 1 à 20 objets
au format de `place_order`. Le serveur valide toutes les lignes avant l’unique
[requête groupée OKX](https://www.okx.com/docs-v5/en/#order-book-trading-trade-post-place-multiple-orders).
Une erreur locale bloque le lot entier. Pour chaque instrument, la somme des estimations
soumises au plafond doit aussi respecter ce plafond, sans compensation entre achats et ventes.

Dans `results`, l’ordre des lignes suit la demande. Les réponses sont associées par
`client_order_id`. `accepted` indique un accusé de réception, `rejected` un refus et `unknown`
une issue incertaine, par exemple si un identifiant manque ou apparaît deux fois.
En cas de réponse partielle, vérifiez les lignes incertaines avec `get_order`.
Ne renvoyez jamais automatiquement le lot.

## DCA automatisé en simulation

```sh
okx-mcp automate -input examples/automation/dca.json
```

[Programme d’exemple](examples/automation/dca.json) avec 50 USDT fictifs, par tranches de 25. `dca.start_ms` est une date Unix en millisecondes, `interval_ms` la durée d’une période et `amount_usdt` le plafond par achat. La première cotation exécutable de chaque période déclenche au maximum un achat. Les périodes manquées ne sont jamais rattrapées. Chaque achat consomme une tranche du budget programmé, même si l’arrondi au lot laisse des USDT sur le compte. Aucun achat partiel sur la dernière tranche.

Chaque lancement initialise un portefeuille fictif indépendant, sans clé ni envoi d’ordre. Fournir les filtres Spot de la devise de base contre USDT dans `market`, le budget total dans `budget_usdt` et éventuellement `fee_bps` dans la devise reçue (zéro par défaut). Pour le rejeu, fournir 1 à 10 000 cotations chronologiques `quotes` avec prix et tailles en chaînes décimales. Un doublon exact est ignoré. Le courtier exige une quantité entièrement disponible au meilleur prix et applique les filtres du scénario. Une ligne JSON par décision indique la cotation, le motif et l’exécution éventuelle. La dernière contient le bilan, valorisé au dernier prix acheteur.

Pour observer des cotations publiques, retirer `quotes` et ajouter par exemple `-watch 1m -count 60`. L’intervalle minimal est de 5 secondes et le nombre de relevés de 1 à 10 000. Une réponse incohérente ou vieille de plus de 15 secondes interrompt la simulation. Conserver la sortie et le programme pour reproduire un essai. Le redémarrage réinitialise le budget.

## Grille Spot en simulation

```sh
okx-mcp automate -input examples/automation/grid.json
```

Le [scénario de grille](examples/automation/grid.json) emploie le [même format de cotations et de bilan que le DCA](#dca-automatisé-en-simulation). Choisir une seule règle par fichier. `grid.levels` contient 2 à 101 prix strictement croissants, multiples du pas. Chaque intervalle reçoit une part égale du budget, ici 50 USDT fictifs sur chacun des deux intervalles. L’achat se fait si le meilleur vendeur atteint ou passe sous la borne basse. La vente attend un meilleur acheteur au moins égal à la borne haute.

Chaque intervalle a au plus un cycle ouvert. Une seule décision par relevé, ventes prioritaires du bas vers le haut, puis achats du haut vers le bas. `buy_level` et `cycle` relient les deux opérations. La taille doit permettre une revente après frais. Les reliquats et gains restent isolés, les pertes diminuent le capital de l’intervalle concerné.

## Stratégie Spot et journal de simulation

```sh
okx-mcp automate -input examples/automation/strategy.json -journal essai.jsonl
```

La [stratégie d’exemple](examples/automation/strategy.json) engage au plus 50 USDT fictifs sur 100 à la fois. `strategy.entry` est le prix vendeur maximal pour entrer, `target` le prix acheteur minimal pour sortir, `stop` le prix acheteur qui suspend définitivement les entrées de cet essai. Imposer `stop < entry < target`, une enveloppe `amount_usdt` et une limite `max_entries` de 1 à 10 000. Les gains restent à part. Une sortie faute de profondeur au stop reste prioritaire au prochain relevé même en cas de rebond. Son prix effectif peut différer du seuil. Vérifier les réserves restantes à la fin du scénario.

Comme pour le [DCA](#dca-automatisé-en-simulation) et la [grille](#grille-spot-en-simulation), la sortie JSONL journalise chaque décision et chaque exécution fictive. `-journal` crée en plus un fichier local privé distinct, sans écrasement, avec le programme en première ligne, les décisions puis le bilan. L’absence de bilan indique une exécution interrompue ou incomplète.

## Blocage des entrées selon le drawdown

Le serveur local conserve la plus haute valeur en USD observée lors des contrôles d’entrée dans le [solde Trading OKX](https://www.okx.com/docs-v5/en/#trading-account-rest-api-get-balance) (`totalEq`). Il suspend l’augmentation d’exposition dès que la baisse depuis ce sommet atteint `-max-drawdown-bps` (1 à 9 999 points de base, 500 par défaut selon le scénario expérimental). Un contrôle ultérieur au-dessus du plancher permet la reprise. La première mesure valide initialise la référence. Le calcul utilise les valeurs brutes, dépôts et retraits compris. Il ne surveille pas les variations entre deux contrôles.

Sont contrôlés avant envoi les entrées ordinaires ou conditionnelles, les modifications potentiellement risquées, les lots entiers contenant une entrée et les augmentations de levier. Les annulations, clôtures, réductions garanties sur perpétuels, ventes Spot au comptant sans emprunt et diminutions strictes de taille sans changement de prix restent possibles sous les autres contraintes existantes. Le serveur ne modifie aucun ordre déjà ouvert.

Le sommet persiste dans le dossier de configuration utilisateur sous `okx-mcp/risk`, séparément par compte et environnement. Une donnée absente, un `uTime` vieux de plus de 60 secondes ou en avance de plus de 5 secondes, un verrou occupé ou un sommet illisible bloque les entrées. Après un arrêt brutal, vérifier qu’aucun contrôle ne tourne avant de retirer un éventuel dossier vide `.lock`. Conserver le dossier du compte et son fichier `peak-usd` lors des migrations.

## Plan obligatoire avant une entrée

**Changement de format** pour les clients qui utilisent les outils optionnels. Les nouvelles entrées de `place_order`, `place_trigger_order`, chaque ligne d’entrée de `place_batch_orders` et les modifications potentiellement risquées de `amend_order` exigent désormais un objet `plan` validé par l’utilisateur. Les réductions décrites [plus haut](#blocage-des-entrées-selon-le-drawdown) restent possibles sans plan. La protection `place_tp_sl` sur Spot exige le mode comptant sans emprunt.

| Champ du plan | Contrôle |
|---|---|
| `reason` | Motif de l’entrée, non vide, 500 octets maximum |
| `max_size` | Plafond décimal de taille totale dans l’unité de l’ordre |
| `invalidation_price` | Prix décimal au pas de cotation, inférieur à la référence pour un achat, supérieur pour une vente |
| `cost_bps` | Frais et glissement aller-retour estimés, entier de 1 à 9 999 |
| `budget_usdt` | Perte prévue maximale, décimal positif inférieur ou égal à `-max-risk-usdt` (5 par défaut) |

La perte estimée vaut le notionnel USDT multiplié par la somme de la distance relative à l’invalidation et des coûts en fraction. La référence est la limite, le dernier prix pour le marché ou le seuil pour une exécution au marché différée. Un stop attaché doit correspondre à l’invalidation et son prix limite est retenu s’il est plus défavorable. Chaque ligne doit respecter son budget, et la somme des pertes estimées d’un lot doit rester sous le plafond du serveur. Le plan ne crée pas de stop. Les exécutions réelles peuvent s’écarter de l’estimation. Le plafond porte sur une demande et ne cumule pas les demandes successives.

Les refus des contrôles locaux d’entrée sont consignés par catégorie dans `okx-mcp/risk/refusals.jsonl` sous le dossier de configuration utilisateur, avec l’heure, l’outil et l’environnement. Le plan reste local. Les erreurs de protocole avant le gestionnaire MCP et les réponses de la plateforme sont hors de ce journal.

## Archive locale des exécutions

```sh
okx-mcp archive -file spot.json -market SPOT -since 2026-01-01
okx-mcp archive -file spot.json -market SPOT
okx-mcp archive -file spot.json -show
```

Les deux premières commandes exigent une clé de lecture seule. Prévoir un fichier privé par compte, environnement (`-demo` si nécessaire) et marché (SPOT, MARGIN, SWAP, FUTURES ou OPTION). Le premier passage fixe la date de départ UTC. Par défaut, la synchronisation remonte à 88 jours pour rester dans la [fenêtre de trois mois d’OKX](https://www.okx.com/docs-v5/en/#order-book-trading-trade-get-transaction-details-last-3-months). Le dernier relevé s’arrête une minute avant la synchronisation. Relancer régulièrement pour conserver les exécutions au-delà de trois mois, sans purge automatique. La commande ne programme aucune tâche.

Le résumé contient `since_ms`, `through_ms`, `count` et `gaps` (intervalles inclusifs en millisecondes Unix). Une période hors fenêtre est signalée, y compris si la date initiale est trop ancienne. Une requête complète sans exécution compte comme couverte. Une livraison tardive au-delà des 24 heures de recouvrement peut échapper au relevé. Les pages utilisent `ts` et `billId`, le classement utilise `fillTime` si disponible. Identifiants répétés identiques fusionnés, conflit, page en boucle, échec ou dépassement de 1 000 pages sans remplacement du fichier.

`-show` affiche hors ligne l’intégralité du JSON, montants et identifiants compris. Le dossier parent doit exister. Les écritures utilisent un fichier temporaire privé et un verrou `.lock`. Après une interruption, vérifier l’absence de processus actif avant de retirer un verrou résiduel.

## Courbe du capital Trading

```sh
okx-mcp equity -file serie.json -input examples/equity.json -svg capital.svg
okx-mcp equity -file serie.json
```

L’[exemple hors ligne](examples/equity.json) crée une série locale et un nouveau graphique SVG. Les relevés `samples` contiennent `at_ms` et `equity_usd`. Dans un fichier distinct, `-record` ajoute un relevé du compte Trading avec une clé de lecture seule. Répéter à chaque date souhaitée. La commande refuse de mélanger environnements, comptes et relevés fictifs. Sans option de saisie, elle relit le fichier hors ligne.

Déclarer les transferts externes au périmètre Trading dans un fichier JSON contenant `flows`, puis le passer à `-input`. Chaque mouvement a un `id` stable, un `at_ms` Unix après le premier relevé et au plus tard au dernier, un `kind` (`deposit` ou `withdraw`) et un `amount_usd` positif valorisé au moment du transfert. Les doublons identiques sont ignorés et les conflits refusés. L’import de mouvements seuls convient aussi aux séries de compte.

La courbe corrigée soustrait les dépôts nets des retraits cumulés à chaque relevé. `pnl_usd` est la différence avec le capital initial, en USD. Dans l’exemple, 1 180 USD finaux moins 100 d’apports nets et 1 000 initiaux donnent 80 USD de performance. Un flux omis fausse le résultat. Aucun transfert n’est déduit des exécutions. Le graphique contient les montants et reste indépendant du blocage des entrées.

## Alertes de prix locales

```sh
okx-mcp alerts -rules examples/alerts.json -state alertes-test.json -replay examples/prices.json
```

Définir de 1 à 100 [règles](examples/alerts.json) avec un `id` unique, une paire Spot USDT en majuscules, un seuil décimal `threshold` et une direction. `up` signale le passage de strictement en dessous à égal ou au-dessus. `down` fait l’inverse. La première observation initialise la référence sans notification. Il faut repasser du côté opposé pour réarmer la règle. Le [rejeu](examples/prices.json) accepte jusqu’à 10 000 relevés, chronologiques par paire.

Sans `-replay`, la commande lit les derniers prix publics sans clé toutes les minutes. Options `-interval` (minimum 5 s), `-count` (0 jusqu’à interruption) et `-bell` pour un signal sonore local si le terminal le permet. Les cotations absentes ou périmées interrompent le relevé. Les franchissements entre deux observations peuvent passer inaperçus.

Chaque notification est une ligne JSON en sortie standard. Aucune transmission à un tiers. Le fichier `-state` conserve les derniers prix et les 200 derniers franchissements avant leur affichage. Le réutiliser après redémarrage, choisir un autre fichier si les règles changent ou pour recommencer un rejeu.

## Tableau de bord Web local

```sh
okx-mcp equity -file demo-capital.json -input examples/equity.json
okx-mcp alerts -state demo-alertes.json -rules examples/alerts.json -replay examples/prices.json
okx-mcp dashboard -input examples/account.json -equity demo-capital.json -alerts demo-alertes.json -out compte.html
```

Ouvrir `compte.html` directement dans le navigateur. L’[exemple](examples/account.json) est fictif. Les quatre vues présentent les avoirs valorisés en USDT, les positions ouvertes, le capital Trading en USD corrigé des flux et les franchissements récents. La courbe dispose d’un tableau dépliable. Les fichiers `-equity` et `-alerts` sont facultatifs et peuvent avoir des dates différentes.

Pour produire un instantané de compte, remplacer `-input FILE` par `-account` avec une clé de lecture seule et éventuellement `-demo`. La série doit appartenir au même compte et au même environnement. L’option `OKX_HIDE_AMOUNTS=true` bloque la génération. Le fichier contient des montants privés, sans clé ni identifiant de position. Choisir un nouveau nom à chaque export. Le rapport ne lance aucun serveur et n’effectue aucune requête ni actualisation en arrière-plan.

## Accès mobile MCP sur réseau privé

La sous-commande distincte `mobile` est inactive par défaut. Elle expose uniquement `get_asset_price`, `get_instrument`, `get_open_interest` et `get_funding_rate`. Elle ne charge aucune clé OKX et n’hérite ni des outils de compte, ni des options de trading, ni des modules Python.

Interface de configuration, sans installation de service ni ouverture automatique de port.

```text
okx-mcp mobile -listen IP_PRIVÉE:PORT -cert CHAÎNE.pem -key CLÉ.pem -token-file JETON
```

Prévoir une IP privée explicite joignable par le téléphone sur le même réseau ou via un VPN privé, un certificat TLS valide pour cette IP et reconnu par le téléphone, et une clé TLS privée. Le fichier de jeton local doit être privé (0600), contenir 32 octets aléatoires encodés en 64 caractères hexadécimaux et rester distinct des clés OKX. Le jeton est lu au lancement. Pour le révoquer, arrêter le service, changer le fichier et reconfigurer le client.

Le client natif doit prendre en charge TLS 1.3, le [transport MCP Streamable HTTP](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports) sans session en POST sur `https://IP_PRIVÉE:PORT/mcp` et l’en-tête `Authorization: Bearer <jeton>`. Les clients imposant OAuth interactif ou un en-tête navigateur `Origin` ne sont pas compatibles. Aucun paramètre d’URL, aucune adresse générique. Quatre requêtes simultanées et corps de 64 Kio maximum par requête. Réserver cet accès au réseau privé.

## Modules Python via MCP

Le serveur local fournit `list_skills` sans argument. Sa réponse inclut `configured` et les 13 entrées du [catalogue](internal/mcpserver/skills.json) avec nom, entrées, sortie et exemple JSON. L’exécution de `run_skill` exige une copie locale de confiance du projet et son environnement Python. Elle reste désactivée par défaut et absente du serveur mobile. Le binaire seul ne contient pas les scripts.

Depuis la racine du projet, préparer une fois l’environnement avec Python 3.12 et les [dépendances](requirements-skills.txt), puis indiquer au serveur le chemin absolu de cette racine.

```sh
python3.12 -m venv .venv
.venv/bin/python -m pip install -r requirements-skills.txt
./okx-mcp serve -skills-dir "$PWD"
```

Sous Windows, le serveur cherche `.venv/Scripts/python.exe`. Conserver le binaire, le catalogue et les scripts à la même révision. Chaque appel attend `name` et `data` et renvoie `name` et `result`. Voici un exemple pour `run_skill` à partir de deux résultats fictifs.

```json
{
  "name": "weekly-performance-digest",
  "data": {
    "theses": [
      {"outcome": {"pnl_dollars": 10, "pnl_pct": 1}},
      {"outcome": {"pnl_dollars": -5, "pnl_pct": -0.5}}
    ]
  }
}
```

| Module d’analyse | Contenu de `data` | Résultat principal |
|---|---|---|
| `crypto-regime-analyzer` | Scores et disponibilité des composantes dans `components` | Score composite, couverture, régime |
| `drawdown-circuit-breaker` | `theses`, `account_size`, `as_of`, éventuellement `config` | Pertes, séries et recommandation sur le calendrier crypto UTC |
| `position-sizer` | Instrument, capital, côté, entrée, lot et stop ou ATR | Taille arrondie et risque estimé |
| `pre-trade-discipline-gate` | `candidates` et `as_of` | Décision par candidat et bilan, sans historique ni rapport externe |
| `signal-postmortem` | `postmortems` avec origine, direction et rendement | Précision et rendement par source |
| `technical-analyst` | `daily_bars`, `direction` et `as_of` | Diagnostic hebdomadaire ou historique insuffisant |
| `trade-performance-coach` | `record` d’une opération | Évaluation du processus et règles de revue |
| `trader-memory-core` | `thesis` selon le [schéma local](skills/trader-memory-core/schemas/thesis.schema.json) | Validation de la thèse et identifiant, sans sauvegarde |
| `weekly-performance-digest` | `theses` déjà sélectionnées pour la semaine | Comptages, résultat réalisé et statistiques |

| Module de recherche | Contenu de `data` | Résultat principal |
|---|---|---|
| `backtest-expert` | Statistiques de backtest crypto, taux en pourcentage | Score, coûts et signaux de fragilité |
| `residual-edge-analyzer` | Rendements alignés dans `strategy_returns`, `factor_columns` et `factor_names` | Régression et diagnostics résiduels, 10 facteurs maximum |
| `strategy-pivot-designer` | `history` avec identifiant et itérations évaluées | Stagnation, trajectoire et recommandation |
| `trade-hypothesis-ideator` | Objectif crypto, contexte, contraintes, éventuellement `hypotheses` | Éléments observés et classement des cartes fournies |

Chaque module expose la fonction décrite dans ce tableau. Aucun appel n’autorise un ordre. La [passerelle Python](scripts/mcp_skills.py) transmet les données par entrée standard dans un processus distinct sans variables OKX. Elle charge les modules et schémas du projet. Elle n’accepte aucune commande ni sélection de fichier par le client. Les accès réseau et écritures Python sont filtrés. Cette précaution suppose des scripts et dépendances de confiance. Ne pas envoyer de secrets. Un appel à la fois, 10 secondes maximum, 256 Kio d’entrée et 1 Mio de sortie. Les erreurs ne renvoient pas la trace Python.

## Levier isolé des perpétuels

`get_leverage` consulte le réglage d’un perpétuel linéaire USDT ou USDC en marge isolée.
Le serveur prend en charge les comptes en mode Futures ou marge multidevise.
Indiquez `net` en mode net, `long` ou `short` en mode long/short.

```json
{"instrument":"BTC-USDT-SWAP","position_side":"net"}
```

Le résultat distingue la valeur actuelle, le maximum de l’instrument, le plafond local et
l’environnement (`demo` ou `live`). Par défaut, le plafond local est nul et le serveur
n’expose pas `set_leverage`. L’activation exige à la fois le trading et l’option de lancement
`-max-leverage N` avec un entier strictement positif. Le plafond des ordres en USDT reste indépendant.
La configuration MCPB par défaut laisse cette modification désactivée.

Avant une modification, faites confirmer par l’utilisateur l’environnement, le contrat, le côté,
le levier actuel et la cible. `set_leverage` reprend `instrument` et `position_side`, puis attend
`environment`, `expected_leverage` (texte), `leverage` (entier positif) et `confirmed` (booléen).
Le serveur vérifie à nouveau les permissions de la clé et la valeur courante. Il refuse une
cible dépassant l’un des deux plafonds. OKX peut appliquer des restrictions supplémentaires.
Une cible déjà en place ne déclenche aucune écriture.

Le serveur relit le réglage après la réponse. Un autre client peut modifier le levier entre les
lectures. Si le résultat reste incertain, vérifiez-le avec `get_leverage` avant toute autre action.
Les tests d’écriture utilisent uniquement des réponses simulées.

Références OKX · [Consultation](https://www.okx.com/docs-v5/en/#trading-account-rest-api-get-leverage) · [Modification](https://www.okx.com/docs-v5/en/#trading-account-rest-api-set-leverage)

## Intérêt ouvert des contrats

L’outil MCP `get_open_interest` interroge les données publiques d’un perpétuel (`SWAP`) ou
d’un contrat à échéance (`FUTURES`, suffixe AAMMJJ). Il fonctionne sans clé API.
Les paires Spot et les options sont exclues de cet outil.

```json
{"instrument":"BTC-USDT-SWAP","period":"1h","limit":24}
```

- `period` vaut `5m` par défaut. Autres choix possibles · `15m`, `30m`, `1h`, `2h`, `4h`, `1d` (jour UTC).
- `limit` demande de 0 à 100 observations historiques, 12 par défaut. Zéro récupère uniquement le relevé courant.
- `current` et chaque point de `history` donnent l’heure UTC, le nombre de contrats, la quantité de crypto indiquée par `coin` et la valeur en USD. L’historique est trié du plus ancien au plus récent.
- `history_complete` vérifie le nombre et l’espacement des points historiques. Le relevé courant est indépendant. Aucune lacune n’est interpolée.
- `change_contracts` compare le relevé courant au plus ancien point reçu. `change_pct` exprime cette variation en pourcentage, arrondie à huit décimales. Il est absent si la base vaut zéro. Sans historique, les deux variations sont absentes.

Les deux lectures utilisent le [relevé courant OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-open-interest)
et l’[historique des contrats OKX](https://www.okx.com/docs-v5/en/#trading-statistics-rest-api-get-contract-open-interest-history).
Une erreur de lecture remonte au client MCP.

## Taux de financement des perpétuels

L’outil MCP `get_funding_rate` lit les données publiques d’un perpétuel `SWAP`, sans clé
ni accès au solde du compte de financement. Les futures à échéance et les paires Spot sont exclus.

```json
{"instrument":"BTC-USDT-SWAP","limit":3}
```

La [prévision publiée par OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-funding-rate)
à l’instant `as_of` s’applique à l’échéance `funding_at`. Le champ facultatif
`following_funding_at` désigne l’échéance suivante. L’intervalle entre règlements peut varier.
L’outil refuse une prévision dont l’échéance est déjà passée.

`limit` demande de 0 à 400 règlements passés, 12 par défaut. Zéro évite la lecture de
l’[historique OKX](https://www.okx.com/docs-v5/en/#public-data-rest-api-get-funding-rate-history).
Les lignes de `history` sont triées par date UTC croissante. Chacune sépare la prévision
`forecast_rate` du taux appliqué `realized_rate`. Un taux absent reste omis.

Les taux sont des fractions décimales signées sous forme de texte. Ainsi, `-0.0001`
correspond à −0,01 %. Les heures de règlement sont en UTC.

## Carnet Spot et WebSocket

Pour obtenir le carnet à un instant donné, utiliser l’outil MCP `get_order_book`. Pour suivre chaque
mise à jour, utiliser la commande `books` dans le terminal. Les deux utilisent le
[canal public OKX `books`](https://www.okx.com/docs-v5/en/#order-book-trading-market-data-ws-order-book-channel)
pour les paires Spot cotées en USDT. Aucun accès au compte ni passage d’ordre.

### Consulter le carnet via MCP

> Affiche les 20 meilleurs niveaux d’achat et de vente de BTC-USDT après 10 mises à jour. Précise l’heure UTC et signale toute resynchronisation.

```json
{
  "instrument": "BTC-USDT",
  "depth": 20,
  "updates": 10
}
```

| Paramètre | Effet |
|---|---|
| `instrument` | Paire Spot USDT obligatoire. |
| `depth` | Nombre maximal de niveaux affichés de chaque côté, de 1 à 400. Par défaut, 10. |
| `updates` | Nombre de messages incrémentaux à attendre après le dernier instantané, de 0 à 50. Par défaut, 0 renvoie l’instantané. L’appel MCP est limité à 20 secondes. |
| `offline` | Par défaut, `false`. Avec `true`, omettre `updates` pour rejouer la dernière capture locale de la paire sans connexion. |

La réponse contient `offline` et `book`. Les achats (`bids`) sont triés par prix décroissant et les ventes
(`asks`) par prix croissant. Dans chaque niveau, `price` est en USDT et `quantity` en unités de l’actif.
Les horodatages UTC `observed_at` et `received_at` indiquent la génération chez OKX et la réception locale.
`sequence` désigne le dernier message, `updates` le nombre de mises à jour depuis le dernier instantané et
`resyncs` le nombre d’instantanés de remplacement.

Après un appel en direct réussi à `get_order_book` ou `analyze_order_book`, le serveur remplace la dernière capture de cette paire et de cet
environnement. Par défaut sous Linux, le fichier se trouve dans
`~/.cache/okx-mcp/books/live/BTC-USDT.jsonl`. Définir `OKX_BOOKS_DIR` pour changer le dossier parent de
`live/` et `demo/`. Le serveur enregistre le flux complet reçu, même si l’affichage est limité à cinq niveaux.
Pour relire la dernière capture, envoyer par exemple les arguments suivants.

```json
{"instrument": "BTC-USDT", "depth": 5, "offline": true}
```

Une relecture conserve les heures d’origine. Une capture absente ou invalide provoque une erreur.
Un appel en direct qui échoue ne renvoie jamais le carnet sauvegardé.

### Suivre et enregistrer les mises à jour dans le terminal

Depuis la racine du projet, après compilation, la première commande affiche un instantané puis dix mises
à jour. La seconde reconstruit les mêmes états hors ligne à partir du fichier créé.

```bash
./okx-mcp books -instrument BTC-USDT -depth 5 -updates 10 -record btc-books.jsonl
./okx-mcp books -instrument BTC-USDT -depth 5 -replay btc-books.jsonl
```

Sans `-updates`, le suivi reste actif jusqu’à Ctrl+C ou jusqu’à la fin du fichier en relecture.
Utiliser `-updates 0` pour le seul instantané. Chaque ligne de sortie JSON représente un état validé.
Le fichier créé avec `-record` conserve les événements reçus et leur heure de réception. Choisir un nom
de fichier libre, le programme refuse tout écrasement. Un enregistrement continu peut grossir sans limite.
Utiliser `-demo` à la capture et à la relecture pour le flux de démonstration.

### Contrôles de continuité

Une mise à jour remplace la quantité d’un niveau ou le supprime si elle vaut zéro. Le numéro précédent
doit correspondre au dernier identifiant reçu. Une rupture de séquence, une déconnexion ou un carnet
croisé invalide le carnet courant. Le programme suspend la publication, tente de se reconnecter et attend
un nouvel instantané. Après trois tentatives de reconnexion infructueuses consécutives, il signale une erreur.
Les messages de plus de 15 secondes ou en avance de plus de 2 secondes sont refusés à la réception.
La relecture applique les mêmes contrôles avec l’heure enregistrée et s’arrête sur une anomalie.

## Profondeur et glissement

L’outil MCP `analyze_order_book` simule un achat et une vente **indépendants sur le même carnet Spot**.
Il utilise jusqu’à 400 niveaux par côté, sans clé API ni transmission d’ordre. Dans le client MCP, on peut par exemple demander

> Sur BTC-USDT, simule 500 USDT à l’achat puis séparément à la vente. Indique la profondeur à 5 points de base, le prix moyen, le glissement et le montant que le carnet ne couvre pas.

```json
{
  "instrument": "BTC-USDT",
  "size_usdt": "500",
  "band_bps": "5",
  "updates": 10
}
```

Fournir une paire Spot USDT et **une seule taille** sous forme de chaîne décimale positive.

| Paramètre | Interprétation |
|---|---|
| `size_usdt` | Budget à dépenser à l’achat et produit brut à obtenir à la vente. Les quantités de crypto peuvent différer. |
| `quantity` | Quantité d’actif à acheter ou à vendre dans chaque simulation, par exemple `"0.01"` pour 0,01 BTC. |
| `band_bps` | Distance maximale au milieu du carnet pour la profondeur. Par défaut 5 pb (0,05 %). Valeur strictement comprise entre 0 et 10 000. |
| `updates` | En direct, attendre de 0 à 50 mises à jour après l’instantané, 10 par défaut. Délai maximal de 20 secondes. |
| `offline` | Avec `true`, omettre `updates`. Relire la dernière capture MCP de cette paire dans le même environnement. |

Pour comparer plusieurs tailles sur un carnet identique, réaliser une première capture puis envoyer les
autres demandes hors ligne. Vérifier que `analysis.sequence` et `analysis.observed_at` restent identiques.

```json
{"instrument": "BTC-USDT", "quantity": "0.01", "offline": true}
```

### Lire les estimations

L’achat (`analysis.buy`) consomme les offres de vente par prix croissant. La vente (`analysis.sell`)
consomme les offres d’achat par prix décroissant. Le dernier niveau peut être consommé en partie.

| Résultat par côté | Signification |
|---|---|
| `depth_usdt` | Somme des prix multipliés par les quantités dans la bande, bornes incluses. Si `band_truncated` vaut `true`, les 400 niveaux s’arrêtent à l’intérieur de la bande et le montant est un minimum observable. |
| `visible_levels`, `visible_usdt` | Nombre de niveaux reçus et valeur cumulée sur tout le côté du carnet. La simulation peut dépasser la bande de profondeur. |
| `complete`, `unfilled_size` | Si le carnet est insuffisant, `complete` vaut `false`. Le reliquat est exprimé dans `analysis.size_unit` (`usdt` ou `base`). |
| `filled_quantity`, `filled_usdt` | Quantité de crypto et montant brut réellement couverts par les niveaux simulés. |
| `levels_used`, `best_price`, `worst_price` | Nombre de niveaux consommés, meilleur prix et dernier prix utilisé. |
| `average_price`, `slippage_bps` | Prix moyen pondéré de la partie couverte et écart défavorable en points de base par rapport au meilleur prix du côté consommé. |

Par exemple, pour acheter 3 unités quand 1 unité est disponible à 101 USDT et 3 à 104 USDT,
la simulation consomme 1 unité à 101 et 2 à 104. Elle donne 309 USDT au total, soit **103 USDT par
unité** et environ **198,02 pb** de glissement par rapport à 101. Si la taille dépasse le carnet,
le prix moyen porte uniquement sur la quantité couverte. Le calcul ignore les frais, les pas de marché,
la latence, les annulations et les soldes du compte. Il ne garantit aucune exécution.

### Stabilité de l’écart

`analysis.spread` mesure l’écart achat-vente en points de base par rapport au milieu du carnet.
`current_bps`, `min_bps`, `max_bps` et `observations` décrivent les messages reçus depuis le
dernier instantané. Une resynchronisation réinitialise ces statistiques.

Le calcul de `p95_30m_bps` retient le dernier relevé de chaque seconde UTC terminée, d’après
l’heure du carnet chez OKX. Il faut une observation pour chacune des 1 800 dernières secondes.
Une fenêtre incomplète donne `null` et `sampled_seconds` indique la couverture. Une capture MCP
ponctuelle est trop courte pour calculer cette statistique.

Pour analyser une période longue, enregistrer le flux en continu dans le terminal. Laisser tourner
la première commande un peu plus de 30 minutes puis l’arrêter avec Ctrl+C. La seconde commande
relit le fichier hors ligne et produit un seul rapport sur le dernier état, à 500 USDT et 5 pb.
La redirection de la première commande évite d’afficher les mises à jour sous Linux et macOS.

```bash
./okx-mcp books -instrument BTC-USDT -record btc-30min.jsonl > /dev/null
./okx-mcp books -instrument BTC-USDT -replay btc-30min.jsonl -analyze-usdt 500
```

Le rapport utilise tous les niveaux enregistrés, quel que soit le réglage d’affichage `-depth`.
Une seconde sans observation reste manquante. Le programme ne prolonge pas artificiellement le dernier prix.

## Bougies OHLCV Spot

L’outil MCP `get_candles` renvoie les bougies clôturées d’une paire Spot cotée en USDT, sans clé API.
Il utilise l’[historique public OKX](https://www.okx.com/docs-v5/en/#order-book-trading-market-data-get-candlesticks-history)
et conserve localement les données confirmées. Depuis un client MCP connecté au binaire de cette branche, demander par exemple

> Récupère les 20 dernières bougies clôturées de BTC-USDT sur 1 min, 5 min et 1 h. Indique l’heure de la dernière clôture pour chaque période et signale les lacunes.

### Paramètres de get_candles

```json
{
  "instrument": "BTC-USDT",
  "timeframes": ["1m", "5m", "1h"],
  "limit": 20,
  "as_of": "2026-12-18T23:27:19Z",
  "offline": false
}
```

| Paramètre | Utilisation |
|---|---|
| `instrument` | Seul champ obligatoire. Une paire Spot telle que `BTC-USDT`. |
| `timeframes` | Une à trois périodes distinctes. Par défaut, les trois périodes de l’exemple. |
| `limit` | Nombre de périodes attendues **par série**, de 1 à 600. Par défaut, 20. |
| `as_of` | Heure de référence commune au format RFC 3339 avec fuseau. Par défaut, début de l’appel. Les dates futures sont refusées. |
| `offline` | Avec `true`, lire uniquement les fichiers locaux. Par défaut, compléter les données manquantes depuis OKX. |

### Lire les séries sans utiliser de données futures

Chaque série couvre les ouvertures comprises entre `start` inclus et `end` exclu. Les heures sont en UTC.
Pour l’exemple ci-dessus, la dernière clôture admissible tombe à **23 h 27** en 1 min, **23 h 25**
en 5 min et **23 h 00** en 1 h. Une bougie doit être confirmée par OKX et avoir clôturé au plus tard
à `as_of`. Cette règle vaut aussi en relecture locale. Pour rejouer plusieurs décisions historiques,
recalculer la fenêtre à l’heure de chaque décision.

Dans `series[].candles`, les bougies sont triées de la plus ancienne à la plus récente.
Chaque ligne donne `open_time`, `close_time`, `open`, `high`, `low`, `close`, le volume en unités
de l’actif (`volume`), le montant échangé en USDT (`volume_usdt`) et `confirmed: true`.
Les prix et les volumes restent des chaînes décimales.

Si `complete` vaut `false`, consulter `missing_open_times` dans chaque série. Les créneaux manquants
restent vides, sans interpolation ni remplacement par une bougie plus ancienne. Les doublons identiques
sont dédupliqués. Deux valeurs différentes pour une même ouverture provoquent une erreur.

### Relire une fenêtre hors ligne

1. Appeler `get_candles` avec le réseau disponible et conserver le champ `as_of` de la réponse.
2. Reprendre la même paire, les mêmes périodes, la même limite et cet horodatage avec `offline` à `true`.
3. Vérifier `complete`. Une archive vide renvoie la liste des créneaux manquants sans requête réseau.

Le serveur range les fichiers JSON par environnement, paire, période et jour UTC.
Sous Linux, un exemple de chemin par défaut est `~/.cache/okx-mcp/candles/live/BTC-USDT/1m/2026-12-18.json`.
Pour conserver les fichiers hors du cache système, définir `OKX_CANDLES_DIR` dans la configuration du serveur.
Les modes démo et réel ont des dossiers distincts. Le serveur lit les données à la demande, sans collecte
en arrière-plan ni purge automatique. Les bougies ne permettent pas de reconstituer la file d’attente du carnet.

## Régime de marché Spot

L’outil MCP `analyze_spot_regime` classe une paire Spot contre USDT à un instant donné.
Il utilise les [bougies clôturées](#bougies-ohlcv-spot) de la paire et de BTC-USDT.
Il fonctionne sans clé, ne lit aucun solde et ne transmet aucun ordre.

Pour rejouer la décision du 18 décembre 2026 à 23 h UTC, utilisez ces arguments.

```json
{"instrument":"ETH-USDT","as_of":"2026-12-18T23:00:00Z"}
```

Seul `instrument` est obligatoire. Sans `as_of`, le serveur fixe l’heure au début de l’appel.
Le premier appel complète l’historique local avec les données publiques. Pour vérifier le résultat
sans réseau, répétez l’appel avec le même `as_of` et `"offline":true`. La production et la démo
utilisent des répertoires distincts. Une date future est refusée.

### Interpréter le résultat

`regime` donne le classement final. Lorsque `abstain` vaut `true`, la simulation doit bloquer
toute nouvelle entrée. Les motifs figurent dans `reasons`. Chaque élément de `markets` détaille
le classement de la paire concernée et les contrôles effectués (`checks`), du plus ancien au plus récent.

| Régime | Conditions |
|---|---|
| `uptrend` | EMA 20 au-dessus de l’EMA 50, variation de l’EMA 20 positive sur trois heures et clôture de 5 min au-dessus du VWAP |
| `downtrend` | EMA 20 sous l’EMA 50, variation négative et clôture de 5 min sous le VWAP |
| `neutral` | Direction non confirmée, données insuffisantes, désaccord avec BTC ou choc sur la clôture précédente |
| `shock` | Incident signalé ou dépassement d’un seuil sur la dernière observation. Ce contrôle est prioritaire |

La direction doit être identique aux **deux dernières clôtures de 5 min**. Pour une autre paire
que BTC-USDT, BTC doit aussi confirmer la même direction. Un BTC neutre entraîne l’abstention.
`abstain: false` indique uniquement que ce filtre est satisfait. Les contrôles de liquidité,
de budget et de risque restent séparés. L’outil ne modifie pas les commandes de trading.

Chaque contrôle utilise les 100 dernières clôtures horaires disponibles à cet instant.
L’EMA démarre à la moyenne simple des 20 ou 50 premières clôtures, puis applique le coefficient
`2 / (période + 1)`. `ema20_change_3h` mesure la différence signée avec l’EMA 20 trois heures plus tôt.
À 23 h 00, le contrôle de 22 h 55 s’arrête à la clôture horaire de 22 h 00. Celui de 23 h 00 peut
utiliser la nouvelle clôture. L’ensemble demande donc 100 ou 101 bougies horaires selon l’heure.

Le VWAP glissant divise le volume total en USDT par la quantité totale échangée sur les 12 dernières
bougies de 5 min. Il faut 13 bougies pour les deux contrôles. Un trou dans l’historique
(`missing_5m`, `missing_1h`) ou un volume inutilisable (`invalid_volume`) bloque la confirmation.
Une erreur de lecture du cache ou de l’API interrompt l’analyse.

### Tester les chocs

Les seuils sont expérimentaux. `parameters` reprend les options appliquées. Les mesures externes
doivent correspondre à l’instant de décision. L’outil ne mesure lui-même ni l’écart ni la latence.

| Paramètre | Comportement |
|---|---|
| `max_range_bps` | Seuil de 200 points de base par défaut, choisi pour la simulation. L’amplitude de chaque bougie de 5 min vaut `10000 × (haut − bas) / ouverture`. |
| `incident` | Avec `true`, renvoie immédiatement `shock` sans charger les bougies. |
| `spread_bps`, `max_spread_bps` | Si l’écart est fourni, le comparer au seuil de 2 points de base par défaut. |
| `latency_ms`, `max_latency_ms` | Fournir ensemble la mesure et le seuil en millisecondes entières, ou omettre les deux. |

Les valeurs en points de base sont des chaînes décimales positives ou nulles. L’égalité avec un seuil
est admise. Un dépassement de l’amplitude sur la dernière clôture de la paire ou de BTC déclenche
`shock`. Un dépassement sur l’avant-dernière clôture impose d’attendre deux clôtures sans choc.
Pour tester une interruption sans accès réseau, appelez l’outil avec `{"instrument":"BTC-USDT","incident":true}`.

## Hausses et baisses Spot

L’outil MCP `get_spot_movers` classe les paires Spot USDT actives sur les 24 heures glissantes
de chaque relevé. Il lit les instruments et les tickers publics en deux requêtes groupées.

```json
{"limit":5,"min_volume_24h_usdt":"100000"}
```

Le seuil de volume est inclusif et vaut zéro par défaut. `limit` s’applique séparément aux
hausses et aux baisses, de 1 à 50, avec 10 par défaut. Le tri utilise la variation exacte
`100 × (last / open_24h − 1)` et départage les égalités par identifiant croissant.
Les cours stables sont comptés dans `unchanged`. Les compteurs `excluded` expliquent les
exclusions, y compris les données anciennes et les cotations de moins de 24 h lorsque leur
date est fournie. Chaque ligne porte son horodatage UTC. Les mêmes tolérances temporelles
que pour le scanner de liquidité s’appliquent.

## Scanner périodique Spot

La commande `scan` surveille de 1 à 100 paires avec les [filtres de liquidité](#scanner-de-liquidité-spot).
Elle utilise les données publiques, sans charger les clés du compte.

```bash
./okx-mcp scan -pairs BTC-USDT,ETH-USDT,SOL-USDT -interval 30s -count 10
```

Le premier contrôle est immédiat. Le délai après chaque contrôle vaut une minute par défaut,
avec un minimum de cinq secondes. `-count 0` (par défaut) continue jusqu’à Ctrl+C.
Les options `-size-usdt 500`, `-min-volume-usdt 50000000` et `-max-spread-bps 2` règlent les seuils.
`-demo` sélectionne les données de démonstration.

La sortie contient une ligne JSON horodatée par événement, avec les mesures et motifs dans `result`.

| `kind` | Signification |
|---|---|
| `initial` | Première décision exploitable pour la paire |
| `entered` ou `exited` | La paire satisfait désormais les critères ou cesse de les satisfaire |
| `unavailable` | Données absentes, invalides ou indisponibles. La décision précédente est conservée |
| `recovered` | Retour de données valides avec la même décision. Si elle a changé, seule la transition est émise |

Les observations inchangées restent silencieuses. Un échec réseau compte comme une tentative
et le scanner réessaie au prochain contrôle. Si la dernière requête d’une série bornée échoue,
la commande signale une erreur. L’état de surveillance reste en mémoire jusqu’à l’arrêt.

## Indicateurs techniques Spot

L’outil MCP `get_spot_indicators` renvoie les dernières valeurs calculées sur une série
de [bougies clôturées](#bougies-ohlcv-spot). Choisissez `1m`, `5m` (par défaut) ou `1h`,
avec 50 à 600 bougies consécutives, 120 par défaut.

```json
{"instrument":"BTC-USDT","timeframe":"5m","limit":120}
```

`window` indique la première ouverture, la dernière clôture UTC et son cours. Utilisez
`window.end` comme `as_of` et ajoutez `"offline":true` pour reproduire le calcul depuis
le cache. Une série incomplète déclenche une erreur avec la première lacune.

| Indicateur | Calcul |
|---|---|
| RSI 14 | Gains et pertes lissés selon Wilder sur les variations de clôture. Une série constante donne 50 |
| ATR 14 | Lissage de Wilder sur le plus grand écart entre le haut, le bas et la clôture précédente |
| EMA 20 et 50 | Moyenne simple initiale puis pondération exponentielle de coefficient 2 / (période + 1) |
| MACD | EMA 12 moins EMA 26, signal EMA 9 des différences disponibles, histogramme égal à MACD moins signal |
| Bandes de Bollinger | Moyenne des 20 dernières clôtures, plus ou moins deux écarts types de population |

Les valeurs sont arrondies à 24 décimales au maximum. La taille de la fenêtre détermine
l’initialisation des moyennes et peut donc modifier les valeurs lissées.

## Supports et résistances Spot

`get_spot_levels` utilise les mêmes paramètres et contrôles que les [indicateurs](#indicateurs-techniques-spot).

```json
{"instrument":"BTC-USDT","timeframe":"5m","limit":120}
```

Un creux doit être au plus bas des deux bougies précédentes et strictement sous les deux
suivantes. La règle est inversée pour les sommets. Sur un plateau, seule la dernière bougie
peut compter. Les deux dernières bougies de la fenêtre ne peuvent donc pas constituer des
pivots confirmés.

Les creux et les sommets sont regroupés séparément, par prix croissant. Une zone exige au moins
deux tests distincts et sa largeur ne peut dépasser 0,2 % de sa borne basse. Les supports entièrement
au-dessus du dernier cours de clôture et les résistances entièrement en dessous sont écartés.
Le résultat présente jusqu’à dix zones de chaque côté, de la plus proche à la plus éloignée.

`first_test_at` et `last_test_at` datent les pivots en UTC. `confirmed_at` indique la clôture qui
a confirmé le dernier test. `distance_pct` mesure la distance absolue au bord le plus proche
en pourcentage du dernier cours, avec zéro à l’intérieur de la zone. Les listes peuvent être vides.
Ces zones décrivent les observations de la fenêtre et ne prédisent pas un rebond.

## Scanner de liquidité Spot

L’outil MCP `scan_spot_liquidity` vérifie une liste de paires Spot cotées en USDT pour un montant donné.
Il fonctionne **sans clé API**, y compris lorsque le trading est désactivé. Chaque appel lit les deux listes publiques
d’instruments et de cotations Spot. Il ne consulte aucun compte et ne passe aucun ordre.

Après avoir [compilé le serveur](#1-install), connecter le client MCP au nouveau binaire avec l’argument
`serve`. Si un ancien serveur tourne déjà, le redémarrer avec le nouveau binaire. Dans le client MCP, on peut par exemple demander

> Vérifie la liquidité de BTC-USDT, ETH-USDT et SOL-USDT pour 500 USDT avec scan_spot_liquidity. Explique les rejets et précise l’heure de chaque relevé.

Le client peut envoyer les arguments suivants à l’outil.

```json
{
  "pairs": ["BTC-USDT", "ETH-USDT", "SOL-USDT"],
  "size_usdt": "500",
  "min_volume_24h_usdt": "50000000",
  "max_spread_bps": "2"
}
```

Seul `pairs` est obligatoire. Indiquer de 1 à 100 paires distinctes. La casse et les espaces en début et fin
de nom sont normalisés. Les trois paramètres numériques sont des chaînes décimales et l’exemple montre leurs
valeurs par défaut. La taille doit être positive. Le volume minimum et l’écart maximum acceptent zéro.

Le scanner vérifie que la paire est active et que les règles de prix et de quantité sont disponibles.
Il applique ensuite trois seuils inclusifs, avant tout arrondi d’affichage.

| Mesure | Condition par défaut | Motif de rejet |
|---|---|---|
| `volume_24h_usdt` | Au moins 50 millions d’USDT échangés sur 24 h | `low_volume` |
| `spread_bps` | Au plus 2 points de base entre les meilleurs prix, par rapport à leur moyenne | `wide_spread` |
| `level_usdt` | Au moins 5 fois la taille demandée de chaque côté au meilleur prix, soit 2 500 USDT pour 500 USDT | `insufficient_level` |

La réponse contient l’heure du scan (`generated_at`), les seuils appliqués et une ligne par paire dans
`results`, dans l’ordre demandé. Chaque ligne donne `instrument`, l’heure UTC du relevé si disponible
(`observed_at`), les mesures calculables, un statut (`status`) et les motifs (`reasons`).

- `passed` indique que les trois seuils sont satisfaits.
- `rejected` indique quels seuils ont échoué. Plusieurs motifs peuvent se cumuler.
- `unavailable` indique une paire inactive ou des données manquantes, dupliquées ou invalides.
  Un relevé de plus de 15 secondes (`stale_ticker`) ou en avance de plus de 2 secondes (`future_ticker`)
  est écarté, tout comme un meilleur achat supérieur ou égal à la meilleure vente (`crossed_book`).

Lorsque `evaluated` vaut zéro, aucune paire n’a pu être évaluée. Si `evaluated` est positif et `passed`
vaut zéro, toutes les paires évaluées ont échoué aux filtres. Une panne de la requête publique produit
une erreur de l’outil. Le scanner ne remplace jamais un relevé par les exemples du simulateur.

Ce contrôle ponctuel porte sur le premier niveau du carnet. Il ne mesure ni le glissement sur plusieurs
niveaux ni la stabilité de la liquidité. Un résultat favorable ne garantit aucune exécution.

## Rentabilité des cycles Spot

L’outil MCP `calculate_spot_profitability` calcule les résultats de deux cycles indépendants à partir
de prix fournis. Il fonctionne hors ligne, sans clé, sans consultation du compte et sans envoi d’ordre.
Pour reproduire l’exemple du [simulateur Python](#simulation-spot-hors-ligne), appelez l’outil avec ces arguments.

```json
{"buy_price":"99","sell_price":"100"}
```

Les valeurs sont des chaînes décimales avec un point, sans exposant, de 20 chiffres au maximum
de chaque côté du point. Le champ `defaults_used` énumère les paramètres pour lesquels le calcul
a repris les hypothèses du prototype. Un point de base (pb) vaut 0,01 %.

| Paramètres | Valeurs par défaut | Rôle |
|---|---|---|
| `buy_price`, `sell_price` | Obligatoires | Prix d’exécution en USDT par unité, strictement positifs, écart et glissement inclus |
| `size_usdt` | 500 | Montant initial en USDT ou valeur brute des unités vendues, strictement positif |
| `buy_fee_bps`, `sell_fee_bps` | 10 chacun | Commissions en pb, de 0 inclus à 10 000 exclus, prélevées sur l’actif reçu à chaque étape |
| `win_probability_pct` | 60 | Probabilité de succès supposée, entre 0 et 100 % inclus |
| `gain_bps`, `loss_bps` | 60 et 40 | Amplitudes brutes du gain et de la perte du modèle, toutes deux positives en pb |
| `other_costs_bps` | 4 | Coût supplémentaire de l’aller-retour en pb, positif ou nul, réservé au modèle probabiliste |

- **Achat puis vente** (`buy_then_sell`). Les 500 USDT achètent des unités à 99. Leur revente à 100
  donne environ **+4,040909 USDT** (`net_usdt`). Le prix de vente à l’équilibre
  (`break_even_sell_price`) est d’environ 99,198297 USDT.
- **Vente puis rachat** (`sell_then_buy`). La vente de 5 unités déjà détenues à 100 finance leur
  rachat à 99. Le solde augmente de **0,04040909 unité** environ (`net_base`). Le prix maximal
  de rachat pour conserver les 5 unités (`break_even_buy_price`) est de 99,8001 USDT.

Ces deux calculs supposent des exécutions complètes, sans arrondi au pas de prix ou de quantité.
Si vous utilisez les prix moyens de [l’analyse du carnet](#profondeur-et-glissement), vérifiez que
la quantité a pu être entièrement exécutée. Le glissement est déjà compris dans ces prix.

Le **modèle probabiliste** (`binary_model`) utilise des hypothèses indépendantes des deux prix.
Il pondère le gain et la perte selon la probabilité fournie, puis soustrait la somme des deux
commissions et des autres coûts. Avec les valeurs par défaut, l’espérance est de **−4 pb**, soit
**−0,20 USDT** sur 500 USDT. L’équilibre exige 64 % de succès (`break_even_probability_pct`).
Au-delà de 100 %, `break_even_possible` vaut `false`. L’outil ne prédit aucune probabilité de succès.

## Portefeuille fictif Spot

L’outil MCP `simulate_spot_portfolio` rejoue les mouvements fictifs d’un portefeuille et compare
sa valeur finale à celle d’un témoin qui conserve les mêmes actifs de départ. Il fonctionne sans
réseau, sans clé et sans accès au compte. Chaque appel repart des soldes fournis.
Pour prolonger une simulation, renvoyez les soldes initiaux et la liste complète des mouvements.

### Exemple de vente puis rachat

Le scénario démarre avec 80 SOL dont 60 protégés, et 2 000 USDT disponibles. Les prix et
les quantités sont fictifs. Les montants reçus incluent déjà les frais.

```json
{
  "initial": [
    {"asset":"SOL","protected":"60","available":"20","price_usdt":"100"},
    {"asset":"USDT","available":"2000"}
  ],
  "events": [
    {"kind":"sell","cycle_id":"s1","asset":"SOL","amount":"5","received":"499.5"},
    {"kind":"deposit","asset":"USDT","amount":"100"},
    {"kind":"close","cycle_id":"s1","asset":"SOL","amount":"499.5","received":"5.04"}
  ]
}
```

Après la vente, les 499,5 USDT restent réservés au rachat de SOL pour le cycle `s1`.
Pour examiner la réserve dans `open_cycles`, retirez le dernier événement de l’exemple.
L’apport de 100 USDT bénéficie aux deux portefeuilles. Le rachat restitue 5 SOL au capital
disponible et isole 0,04 SOL de gain. À 100 USDT par SOL, le portefeuille géré vaut
**10 104 USDT** et le témoin **10 100 USDT**. L’écart est de **+4 USDT**.

### Décrire les mouvements

`initial` contient de 1 à 100 actifs distincts. Déclarez chaque actif utilisé, même avec un solde nul.
Les champs `protected` et `available` valent zéro par défaut. Le prix final `price_usdt` est obligatoire
et strictement positif, sauf pour USDT qui vaut toujours 1 et dont la ligne peut être omise.
Les quantités et prix sont des chaînes décimales sans exposant, avec au plus 20 chiffres de chaque
côté du point. Les montants des mouvements doivent être strictement positifs.

`events` est facultatif. Les mouvements sont appliqués dans l’ordre de la liste, jusqu’à 1 000 par appel.

| `kind` | `asset` | `amount` | `received` |
|---|---|---|---|
| `deposit` ou `withdraw` | Devise du flux | Quantité ajoutée ou retirée des deux portefeuilles | Omettre |
| `buy` | Crypto achetée | USDT disponibles dépensés | Unités nettes réservées à la revente |
| `sell` | Crypto vendue | Unités disponibles vendues | USDT nets réservés au rachat |
| `close` | Même crypto qu’à l’ouverture | Réserve entière du cycle | USDT nets après revente ou unités nettes après rachat |

Attribuez à chaque ouverture un `cycle_id` unique de 1 à 64 caractères (lettres ASCII, chiffres,
point, tiret ou tiret bas). Réutilisez-le uniquement pour sa clôture. Les apports et retraits
n’ont aucun `cycle_id`. Un solde disponible insuffisant, une réserve différente ou déjà consommée
invalide le scénario entier. L’erreur indique l’élément en cause, avec des indices à partir de zéro.

### Lire les soldes

Dans `balances`, le total de chaque actif additionne le socle protégé (`protected`), le disponible
(`available`), les réserves (`reserved`) et les gains isolés (`gains`). Seul le disponible peut
financer une nouvelle opération ou un retrait. Une perte réduit ce disponible sans compensation.
`closed_cycles` détaille le résultat signé par cycle dans la devise engagée au départ.

`passive` suit le solde initial augmenté des flux externes nets (`net_flow`). Les deux valorisations
utilisent les mêmes prix finaux. `difference_usdt` vaut `managed_usdt` moins `passive_usdt` et tient
compte des réserves ouvertes, déjà incluses une fois dans le total. Cet écart peut donc varier avant
la clôture des cycles.

L’outil prend les montants nets comme hypothèses. Il ne vérifie pas la faisabilité d’une exécution
sur le marché. Pour calculer les exécutions à partir de prix et de quantités disponibles,
utilisez le [courtier fictif](#courtier-fictif-et-journal-local).

## Courtier fictif et journal local

Le courtier traite des ordres limités Spot contre USDT sur des données fournies par l’utilisateur.
Il ne se connecte ni à OKX ni à un compte de démonstration. Deux interfaces utilisent le même moteur.

- **MCP** — `simulate_spot_orders` rejoue en mémoire le scénario complet à chaque appel, sans lire ni écrire de journal.
- **Terminal** — `okx-mcp paper` enregistre les événements dans le répertoire indiqué par `-journal`. Sans `-input`, la commande reconstruit le rapport depuis les fichiers existants.

### Reprendre un cycle après redémarrage

Depuis la racine du dépôt, compilez le binaire puis lancez les deux lots fictifs avec un répertoire dédié.

```bash
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp paper -journal state/exemple-sol -input examples/paper/entry.json
./okx-mcp paper -journal state/exemple-sol -input examples/paper/exit.json
./okx-mcp paper -journal state/exemple-sol
```

1. Le [premier lot](examples/paper/entry.json) réserve 5 SOL. La première offre arrive à 25 ms, avant la fin de la latence de 50 ms. À 50 ms, seuls 2 SOL trouvent preneur à 100 USDT. Après commission, 199,8 USDT sont réservés au rachat.
2. Le [deuxième lot](examples/paper/exit.json) fait expirer le reliquat de 3 SOL à 3 000 ms. Le rachat utilise uniquement la réserve et s’exécute en deux fois. Il restitue 2,00799 SOL nets et laisse 0,81 USDT.
3. La dernière commande relit le journal. Au prix fictif de 100 USDT par SOL, le résultat attendu est de **10 001,609 USDT** contre **10 000 USDT** pour le témoin. Répéter les commandes avec les mêmes identifiants conserve ce résultat.

Pour reproduire le premier état via MCP, passez le contenu de `entry.json` comme arguments.
Pour obtenir l’état final, ajoutez les événements de `exit.json` à la fin de son tableau `events`.

### Entrées du courtier

Le premier lot définit les soldes `initial` du [portefeuille fictif](#portefeuille-fictif-spot) et
les règles `markets` de chaque actif de base. Un lot suivant peut contenir uniquement `events`.
La configuration initiale reste fixe. Les quantités, prix et taux sont des chaînes décimales.
Les temps sont des entiers en millisecondes.

| Règle dans `markets` | Application à chaque ouverture et sortie |
|---|---|
| `asset` | Actif de base déclaré dans `initial`, par exemple `SOL` pour SOL-USDT |
| `tick_size` | Arrondir le prix limite à la baisse pour un achat et à la hausse pour une vente |
| `lot_size` | Arrondir la quantité de base à la baisse |
| `min_size`, `max_size` | Refuser les ordres hors limites après arrondi. Le maximum est facultatif |

Chaque événement possède un `id` unique, un `at_ms` positif ou nul et un `kind`.
L’horloge avance uniquement avec les événements, dans l’ordre fourni. Deux événements peuvent
avoir la même heure. Leurs identifiants suivent les mêmes règles que les `cycle_id` du portefeuille.

| `kind` | Autres champs et comportement |
|---|---|
| `buy`, `sell` | `asset`, `price`, `quantity` en unités de base et `ttl_ms`. L’identifiant de l’ouverture devient celui du cycle. Les fonds nécessaires sont réservés dès la soumission. |
| `ask`, `bid` | `asset`, `price` aligné sur le pas, `quantity`. Une offre de vente sert les achats et une offre d’achat sert les ventes. |
| `close` | `order_id` de l’ouverture, `price` et `ttl_ms`. Le sens et la taille sont déduits de la réserve. L’ouverture doit être terminée, expirée ou annulée avec au moins une exécution. |
| `cancel` | `order_id` de l’ordre actif à annuler. Les exécutions déjà effectuées restent acquises. |
| `tick` | Avance l’heure et traite les expirations, sans apport de liquidité. |
| `deposit`, `withdraw` | `asset` et `quantity`. Même mouvement sur le portefeuille et le témoin. |

Une entrée ou une sortie est exécutable à partir de `at_ms + latency_ms` inclus et expire
à `at_ms + ttl_ms` exclu. La latence vaut zéro par défaut et doit rester inférieure à la durée
de validité, limitée à 86 400 000 ms. Tant qu’une sortie partielle reste active, elle seule
peut utiliser la réserve. Après expiration ou annulation, un nouveau `close` avec un nouvel `id`
et le même `order_id` reprend le solde. Une réserve sous le minimum reste visible et bloquée.

**Hypothèse de liquidité.** Chaque `bid` ou `ask` représente une quantité nouvelle et exécutable
à ce prix. Les ordres compatibles la partagent une seule fois, par priorité de prix, puis d’heure
d’activation et enfin d’arrivée. La quantité inutilisée disparaît. Ne recopiez pas des instantanés
successifs d’un même carnet sans isoler la liquidité nouvelle. Le moteur ne modélise pas la file
d’attente réelle ni la probabilité d’exécution.

### Frais, soldes et journal

Chaque ordre peut fixer `fee_bps` entre 0 inclus et 10 000 exclus, avec zéro par défaut.
À chaque exécution, le courtier arrondit la commission au supérieur à 18 décimales et la déduit de
l’actif reçu. Pour la payer avec un troisième jeton, indiquez son symbole dans `fee_asset` et déclarez
son solde disponible et son prix initial en USDT dans `initial`. Un solde insuffisant fait échouer le lot.

Le rapport présente les ordres dans `orders`, les exécutions et commissions dans `fills` et le bilan
dans `portfolio`. Pendant une sortie partielle, `recovered` reste réservé. Après la sortie, un reliquat
d’arrondi ou de prix favorable apparaît dans `residual`. Il compte dans le total et reste isolé.
Le résultat du cycle est exprimé dans la devise engagée. Pour inclure aussi les reliquats et les frais
payés dans un troisième jeton, consultez `portfolio.difference_usdt`.

La commande accepte un fichier ou `-input -` pour lire un objet JSON sur l’entrée standard.
Un lot contient jusqu’à 1 000 événements. Le journal utilise des fichiers JSON numérotés de 8 Mio
au maximum dans un dossier dédié sur un système de fichiers local acceptant les liens physiques.
Chaque lot valide est publié en une fois. Les événements identiques déjà enregistrés sont ignorés.
Un identifiant réutilisé avec un contenu différent, un retour en arrière de l’horloge ou un fichier
illisible interrompt le traitement. En cas de conflit entre deux écritures, rejouez le même lot
avec les mêmes identifiants. Conservez les fichiers numérotés ensemble et dans leur ordre d’origine.

## Contrôles de risque du courtier fictif

Ajoutez **`"risk": {}`** au premier lot de `paper` ou au scénario de `simulate_spot_orders` pour
activer les contrôles. Sans ce champ, les anciens scénarios conservent leur comportement et
aucune des limites ci-dessous ne s’applique. Les paramètres du journal restent fixes après
l’initialisation. Utilisez un nouveau dossier pour changer de configuration. Ces contrôles
concernent uniquement le courtier fictif. Ils n’interviennent jamais dans les ordres réels.

### Reproduire un arrêt d’urgence

Depuis la racine du dépôt, exécutez le [scénario de contrôle](examples/paper/risk.json).

```bash
./okx-mcp paper -journal state/exemple-risque -input examples/paper/risk.json
./okx-mcp paper -journal state/exemple-risque
```

Avec 10 000 USDT de valeur initiale, la vente de 6 SOL à 100 dépasse le plafond de 500 USDT.
Le courtier la refuse et accepte ensuite une vente de 4 SOL. Après exécution de 2 SOL, `halt`
annule le reliquat et bloque une nouvelle entrée. Le rachat des 2 SOL vendus reste possible.
Le scénario vérifie ensuite les deux soldes et consigne la reprise. Le portefeuille retrouve
80 SOL et 2 000 USDT dans cet exemple sans frais.

`risk.log` conserve les motifs des refus, annulations, suspensions et reprises par identifiant
d’événement. Un refus de risque laisse le rejeu continuer. Une erreur de format ou de comptabilité
invalide toujours le lot. Vérifiez aussi `risk.blocks` pour les suspensions globales,
`risk.assets` pour les pauses par actif et `risk.active_cycles` pour les engagements en cours.

### Paramètres expérimentaux

Ces nombres entiers proviennent des hypothèses du [cahier des charges](new-features-gpt/strategie_scalping_ia_okx.md).
Les champs omis ou à zéro dans `risk` reprennent la valeur par défaut. Un point de base (pb) vaut 0,01 %.

| Champ | Défaut | Effet |
|---|---:|---|
| `max_size_bps` | 500 | Limite chaque cycle à 5 % de la valeur courante du portefeuille |
| `budget_bps` | 5 | Plafonne la perte estimée par cycle à 0,05 % du portefeuille |
| `stress_bps` | 70 | Modélise le mouvement défavorable et les coûts de sortie en proportion du montant engagé |
| `max_cycles` | 2 | Compte les ordres d’entrée en attente et les cycles ouverts jusqu’à leur règlement |
| `daily_loss_bps` | 50 | Suspend les entrées dès une perte tactique de 0,5 % de la valeur de début de journée UTC |
| `drawdown_bps` | 500 | Suspend les entrées dès une baisse de 5 % depuis le sommet corrigé des flux |
| `loss_streak` | 3 | Déclenche une pause après trois cycles déficitaires consécutifs sur le même actif |
| `pause_ms` | 1 800 000 | Maintient la pause pendant 30 minutes de temps simulé |

Indiquez le même `group` dans les lignes de `markets` des actifs corrélés. Chaque groupe accepte
un seul cycle à la fois. Par défaut, chaque actif constitue son propre groupe. Une entrée
partiellement exécutée puis expirée conserve sa place jusqu’au règlement du cycle.

Après arrondi, le courtier multiplie la quantité par le plus élevé du prix limite et du dernier
prix de valorisation. À l’exécution, il tient également compte du prix proposé. Il refuse les
montants supérieurs au plafond ou dont la perte sous stress dépasse le budget. Par exemple,
500 USDT à 70 pb représentent 3,50 USDT de perte estimée pour un budget de 5 USDT.
Une simulation peut dépasser cette estimation. Les limites sont réévaluées sur les entrées
encore actives. Les sorties restent soumises aux réserves, aux règles de marché et à la liquidité.

### Suivre les pertes et reprendre

Les événements de contrôle ont aussi un `id` et un `at_ms`. L’horloge et les prix sont fournis
par le scénario. Le courtier ne surveille aucun flux externe.

| `kind` | Champs et comportement |
|---|---|
| `mark` | Actualise `price` en USDT pour `asset` dans les deux portefeuilles. Les événements `bid` et `ask` servent aux exécutions et ne changent pas cette valorisation. |
| `halt`, `feed_lost`, `unknown_order` | Suspend les entrées et annule leurs reliquats, sans liquider les avoirs ni annuler les sorties. Une `note` peut préciser la cause. |
| `reconcile` | Compare `quantity` au total de `asset`, réserves et reliquats inclus. Un écart suspend les entrées sans modifier les soldes. Chaque actif en écart doit ensuite être vérifié avec succès. |
| `resume` | Demande la levée des suspensions avec une `note` obligatoire. Un écart non résolu, la limite quotidienne ou une baisse toujours au seuil empêchent la reprise. La pause par actif suit sa propre échéance. |

Le résultat tactique quotidien (`daily_tactical_usdt`) mesure la variation de l’écart entre
le portefeuille géré et le témoin, cycles ouverts inclus. La dernière valorisation connue avant
le premier événement du jour sert de référence. Les journées suivent les bornes UTC de `at_ms`.
La suspension quotidienne reste active jusqu’au jour suivant.

Le calcul de `drawdown_bps` inclut le socle protégé. Lors d’un apport ou retrait, le sommet
de référence est multiplié par le rapport des valeurs après et avant le flux, pour conserver
le pourcentage de baisse. Après un franchissement, il faut repasser sous le seuil et consigner
une reprise. Les séries de pertes tiennent compte des reliquats et des commissions en jeton tiers.

## Rejeu des stratégies Spot

La commande `backtest` simule des décisions horodatées, sans clé ni accès réseau.
Elle active systématiquement les [contrôles de risque](#contrôles-de-risque-du-courtier-fictif).
Lancez l’[exemple haussier](examples/backtest/up.json) depuis la racine du dépôt.

```bash
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp backtest -input examples/backtest/up.json
```

Le scénario définit `initial`, `markets`, éventuellement `risk`, puis des `plans` et des `events`.
Chaque plan donne un identifiant unique, une heure en millisecondes, un actif, un régime déjà connu,
une quantité de base et un prix limite. Les identifiants de plan sont limités à 48 caractères.
Le préfixe `__` est réservé au moteur. Les événements du courtier décrivent les observations du
marché et les flux. Seule la stratégie crée les ordres. À heure égale, les observations précèdent les plans.

Avec `uptrend`, le moteur achète puis demande la revente des unités nettes à la première
valorisation `mark` qui atteint l’objectif ou l’invalidation, ou à l’échéance au dernier prix connu.
Les seuils partent de la limite arrondie. Les paramètres par défaut sont `target_bps` de 60,
`stop_bps` de 40, `hold_ms` de 300 000 depuis le plan et `ttl_ms` de 3 000 par ordre.
Les frais `fee_bps` et la latence `latency_ms` valent zéro si omis. Précisez-les pour chaque plan.
Une sortie annule le reliquat d’entrée et attend ensuite de la liquidité après latence.
Le rejeu s’arrête à la dernière heure fournie. Ajoutez un `tick` pour faire avancer l’horloge.

`attempts` indique les abstentions, déclencheurs, cycles ouverts et résultats réalisés.
`broker` détaille ordres, exécutions, risque et soldes. L’exemple réalise +1,596202 USDT après frais.

### Vente puis rachat

Pour `downtrend`, déclarez explicitement les actifs autorisés dans `sell_assets`.
Dans [l’exemple baissier](examples/backtest/down.json), le courtier vend 2 SOL déjà disponibles.
Il réserve les 199,8 USDT nets au seul rachat de SOL. Une baisse déclenche l’objectif et une
hausse déclenche l’invalidation. Le rachat à 99 laisse un gain de 0,015982 SOL et 0,018 USDT
de reliquat. Aucun apport ne compense une perte. Une sortie suspendue à la suite d’un
`feed_lost` ou d’un `unknown_order` laisse la réserve ouverte pour examen.

```bash
./okx-mcp backtest -input examples/backtest/down.json
```

### Évaluer les coûts et les non-exécutions

`backtest_spot` accepte les mêmes arguments JSON que la commande `backtest`. L’[exemple de stress](examples/backtest/stress.json)
montre une entrée exécutée à hauteur de 1,5 SOL sur 2. La simulation de référence dégage
0,8975518 USDT. Avec 50 ms de délai supplémentaire, l’offre arrive trop tôt et rien ne s’exécute.

Le tableau `events` accepte les observations et flux du courtier, dans l’ordre, avec des identifiants
uniques. Les niveaux `bid` et `ask` apportent chacun de la liquidité nouvelle à leur prix.
`exit_tolerance_bps` élargit la limite de sortie au-delà du prix de déclenchement, de zéro par défaut.
Un événement `mark` ne fournit jamais de liquidité. Pour tester les déclencheurs sur bougies,
fournissez dans `minutes` du plan 21 à 600 bougies consécutives avec `end_ms`, `high`, `low`,
`close` et `volume`, jusqu’à la dernière minute clôturée. La hausse requiert un repli vers
l’EMA 20 puis une clôture au-dessus du haut précédent avec un volume supérieur à la médiane
des 20 bougies antérieures. La baisse requiert un rebond vers l’EMA puis une clôture sous
le bas précédent. En l’absence de bougies, le plan représente un signal fourni par l’appelant.

`summary` compte les refus, non-exécutions et cycles ouverts ou clos. Le glissement signé
compare chaque exécution au dernier prix de valorisation connu à la soumission. Un coût positif
est défavorable. Les frais et le glissement figurent déjà dans le bilan. Les résultats des cycles
clos incluent les reliquats valorisés à la clôture. Le bloc facultatif `stress` lance un second
rejeu indépendant avec `extra_latency_ms`, `extra_fee_bps`, `adverse_bps` et `remove_liquidity_bps`.
Après réduction de la liquidité, le moteur arrondit la quantité disponible au pas `lot_size`
du marché, vers le bas. Les statistiques correspondantes figurent dans `stressed`.

### Comparaison quotidienne avec le HODL

Le tableau `daily` fournit un point par jour UTC observé, avec les soldes par actif, les valeurs
gérée et passive, les flux du jour valorisés à l’heure du mouvement, l’écart, les coûts, les refus
et la plus forte baisse du jour depuis le sommet corrigé des flux. Les deux portefeuilles
commencent à l’identique. Le témoin conserve ses unités et reçoit les mêmes apports et retraits.
Toutes les valeurs monétaires restent en USDT.

Dans [l’exemple sur deux jours](examples/backtest/benchmark.json), le bloc facultatif `dca` ajoute
un troisième portefeuille. Il investit `amount_usdt` à partir de `start_ms`, toutes les
`interval_ms` millisecondes, au maximum `count` fois. Les achats théoriques utilisent le dernier
prix connu, le pas de quantité et `fee_bps`, sans modéliser la profondeur. Le budget complet doit
tenir dans la trésorerie libre initiale. Un retrait impossible à reproduire interrompt la comparaison.
Les soldes finaux de cet exemple sont 8 396,596202 USDT en gestion simulée, 8 395 en conservation
passive et 8 374,82 avec achats programmés.

### Évaluation prédictive hors échantillon

Le bloc `model` fixe deux dates en millisecondes, `calibration_ms` puis `test_ms`.
L’entraînement précède la première, la calibration occupe la période intermédiaire et le test
commence à la seconde. Les plans dont l’horizon maximal déborde sur la période suivante sont
écartés. Le générateur ci-dessous crée 128 journées **synthétiques** pour tester cette séparation.

```bash
python3 examples/backtest/model.py | ./okx-mcp backtest -input -
```

Deux régressions logistiques régularisées utilisent la direction, le rapport limite/prix, le montant,
les frais, la part de latence dans la validité, les seuils et l’horizon connus au départ.
Le moteur ajuste la normalisation sur l’entraînement et calibre chaque score par une seconde
régression sur la période intermédiaire. Chaque ajustement exige au moins quatre observations
étiquetées et les deux issues. Une entrée même partielle compte comme exécutée. La réussite
correspond à un résultat positif en USDT pour les cycles clos. Les issues inconnues sont exclues
du calcul concerné. Les abstentions initiales restent hors de l’échantillon.

Sur le test, `execution` et `success_if_closed` comparent le score de Brier à celui de la fréquence
historique par régime avec lissage de Laplace. Un score plus bas indique une erreur moindre.
Les classes de probabilité non vides donnent leur fréquence observée et un intervalle de Wilson
à 95 %. Les séries peuvent être corrélées, ces intervalles sont indicatifs.

Un rejeu indépendant conserve les occasions admissibles dont les deux probabilités atteignent
50 %. `reference_test_excess_usdt` et `filtered_test_excess_usdt` mesurent la variation de l’écart
au témoin pendant le test. `results_by_regime` détaille les cycles clos initiés sur cette période.
Dans [l’exemple synthétique](examples/backtest/model.py), le filtre fait moins bien que les règles
simples. Le modèle ne pilote aucun ordre et ne modifie pas le portefeuille de référence.

### Tableau de bord et alertes de simulation

L’option `-dashboard` de la commande locale produit un fichier HTML autonome. Le rapport JSON
reste disponible sur la sortie standard. Depuis la racine du dépôt, générez un [exemple de 14 jours fictifs](examples/backtest/dashboard.py) avec trois incidents.

```bash
mkdir -p build
python3 examples/backtest/dashboard.py | ./okx-mcp backtest -input - -dashboard build/simulation-demo.html
```

Ouvrez `build/simulation-demo.html` dans un navigateur avec JavaScript activé.
Choisissez **Valeur** ou **Écart au HODL**. Survolez la courbe ou utilisez les flèches du clavier
pour consulter un jour UTC. Le journal filtre les cycles par état et affiche leurs frais,
leur glissement et leur résultat dans la devise du cycle. Les comparaisons de stress et du
modèle apparaissent si le scénario les demande.

Dans le JSON de la commande et de `backtest_spot`, `alerts` reprend les incidents du scénario
avec leur heure, leur identifiant et leur motif. Le niveau `critical` signale une suspension,
par exemple une coupure de flux ou un écart de solde. Le niveau `warning` indique notamment
un refus de taille. Les incidents résolus restent dans le rapport. Consultez `broker.risk.blocks`
pour les blocages encore actifs.

Le fichier contient les données du rapport, y compris les notes. Utilisez un nouveau nom à
chaque export, la commande refuse tout écrasement. Le tableau de bord fonctionne sans serveur,
sans surveillance en direct et sans notification externe. L’outil MCP ne crée aucun fichier.

## Simulation Spot hors ligne

Le [simulateur Python](new-features-gpt/simulation_scalping_okx.py) aide à répondre à deux questions.
La quantité affichée au meilleur prix suffit-elle pour la taille envisagée selon les filtres choisis ?
Dans un scénario fictif, quel mouvement couvre les frais d’un aller-retour ?

Le script fonctionne indépendamment du serveur MCP, avec **Python 3.9 ou plus récent** et la bibliothèque standard.
Il ne demande aucune clé, ne lit aucun solde et ne transmet aucun ordre. Les options du serveur
`-demo` et `-enable-trading` ne s’appliquent pas au script.

### Reproduire les exemples

Depuis la racine du dépôt, ces commandes fonctionnent sans réseau.

```bash
python3 new-features-gpt/simulation_scalping_okx.py
python3 new-features-gpt/simulation_scalping_okx.py --taille 100
python3 new-features-gpt/simulation_scalping_okx.py --taille 2000
python3 new-features-gpt/simulation_scalping_okx.py --achat 101 --vente 100
python3 new-features-gpt/simulation_scalping_okx.py --proba 70
python3 new-features-gpt/simulation_scalping_okx.py --help
```

### Lire les trois résultats

**1. Liquidité observée.** Avec les paramètres par défaut, le volume sur 24 h doit atteindre 50 millions
d’USDT, l’écart entre vente et achat doit rester inférieur ou égal à 2 points de base (pb)
et chaque côté du premier niveau doit couvrir au moins cinq fois la taille demandée.
Un point de base vaut 0,01 %. Le script retient le plus petit de `bidPx × bidSz` et `askPx × askSz`.

| Relevé embarqué | Plus petit côté au meilleur prix | 100 USDT | 500 USDT | 2 000 USDT |
|---|---:|---|---|---|
| BTC-USDT | 5 952,05 USDT | À étudier | À étudier | Rejet |
| ETH-USDT | 914,47 USDT | À étudier | Rejet | Rejet |
| SOL-USDT | 6 003,23 USDT | À étudier | À étudier | Rejet |

À 500 USDT, le minimum exigé est de 2 500 USDT de chaque côté. Cela explique le rejet d’ETH.
Les trois relevés historiques ont des heures différentes. Ils ne permettent ni de classer les paires au même instant,
ni de garantir une exécution. « À étudier » indique seulement que les trois filtres sont satisfaits.

**2. Comptabilité de deux cycles indépendants.** Les prix fictifs sont fournis par `--achat` et `--vente`.
Ils restent indépendants des paires du tableau. Avec 500 USDT, un achat à 99, une vente à 100 et 10 pb
de frais par opération, le premier cycle rapporte 4,040909 USDT. Dans l’autre sens, vendre 5 unités
déjà détenues à 100 puis racheter à 99 ajoute 0,04040909 unité. Le seuil de rachat à l’équilibre
est de 99,8001 USDT. Les calculs supposent une exécution complète sans arrondi au pas de marché.

**3. Espérance théorique.** Le dernier calcul pondère un gain de 60 pb et une perte de 40 pb
avec une probabilité de succès fournie par l’utilisateur, puis retire 24 pb de coûts.
À 60 % de succès, le résultat moyen théorique est de **−0,20 USDT** sur 500 USDT. Le seuil
d’équilibre est de 64 %. Le scénario précédent décrit un cycle favorable précis, tandis que
cette moyenne inclut les échecs. Le script n’estime pas la probabilité à partir du marché.

Pour vérifier la sensibilité des calculs, `--achat 101 --vente 100` donne une perte de 5,940099 USDT
sur le premier cycle. Dans un essai séparé, `--proba 70` porte l’espérance à +0,30 USDT sur 500 USDT
sans changer le filtre de liquidité.

### Changer les données et les hypothèses

| Option | Effet |
|---|---|
| Sans source explicite | Utilise les trois relevés embarqués ci-dessus. |
| `--json chemin/tickers.json` | Lit une réponse OKX enregistrée sous la forme `{"code":"0","data":[...]}`. Les dates sont historiques. |
| `--actualiser` | Effectue une requête publique ponctuelle à OKX. Ignore les relevés de plus de 15 s ou en avance de plus de 2 s. |
| `--paires BTC-USDT,ETH-USDT` | Sélectionne les paires Spot cotées en USDT. Avec un fichier ou le réseau, la sélection par défaut couvre BTC, ETH, SOL, XRP, LINK et DOT. |
| `--taille`, `--volume-min`, `--spread-max` | Règle le montant en USDT, le volume minimal en USDT sur 24 h et l’écart maximal en pb. |
| `--frais`, `--frais-achat`, `--frais-vente` | Fixe les frais en pb par opération. Les valeurs propres à chaque côté priment sur le taux commun. |
| `--gain`, `--perte`, `--autres-couts`, `--proba` | Règle les trois hypothèses en pb et la probabilité de succès en pourcentage pour le calcul d’espérance. |

Les options `--json` et `--actualiser` sont exclusives. Une ligne de données doit contenir
`instType` (`SPOT`), `instId`, `ts` (millisecondes UTC), `volCcy24h`, `bidPx`, `askPx`, `bidSz` et `askSz`.
Si aucun relevé n’est exploitable, le script signale une erreur sans substituer les exemples embarqués.

Le [portefeuille fictif MCP](#portefeuille-fictif-spot) permet de comparer ces scénarios à la conservation passive.
Le [cahier des charges](new-features-gpt/strategie_scalping_ia_okx.md) décrit aussi le rejeu des ordres et un modèle à évaluer.
Le [suivi du développement](SUIVI_DEV.md) indique les étapes et les tests prévus.

## Development

```bash
go test -race ./...        # unit tests; no network or real credentials needed
go vet ./...
# Offline reference cases for the scanner, in a Python environment with pytest
python -m pytest -q new-features-gpt
```

The tests cover:

- **OKX client:**
  - signatures, checked against OpenSSL-computed vectors and by a mock HTTPS OKX server that recomputes every one
  - the exact endpoint allowlist, and that order endpoints are refused without trading
  - demo headers, `expTime`, clock resync, rate-limit pauses, and redaction of authentication error messages
- **Permission gate:** Withdraw and unknown permissions are refused in every mode, and Trade only without trading.
- **Trading tools:** the per-order limit and its exemptions, lot/tick/direction checks, account- and position-mode handling, the unknown-outcome message, and that no request is sent for an invalid order.
- **MCP server:** a real MCP client session runs over in-memory transports.

Layout:

```
cmd/okx-mcp/           CLI: serve, setup, status, snapshot, books, scan, backtest, paper, buckets, forget
internal/simulation/   offline Spot ledger, broker, replay, benchmarks and predictive evaluation
internal/dashboard/    standalone HTML reports for Spot simulations
internal/orderbook/    public WebSocket, order book reconstruction and offline replay
internal/okx/          HTTP client, endpoint allowlist, signing, permission evaluation, order requests
internal/portfolio/    price graph and USDT valuation (exact rationals)
internal/buckets/      core/trading split file and the trading ledger (average cost, weekly P&L)
internal/credentials/  environment and OS-keychain storage (live and demo keys)
internal/mcpserver/    MCP tools, permission gate, order checks, caching
internal/export/       private JSON/CSV snapshot files
packaging/             Claude Code plugin, Claude Desktop (MCPB) manifest template
scripts/               cross-compilation and MCPB packaging
skills/                Python analysis, risk and trading journal skills
strategies/            Python strategy research and evaluation skills
new-features-gpt/      standalone Spot simulation and research specification
```

**Before publishing:** change the module path in `go.mod` (`okx-mcp`) to your repository path, and add a LICENSE.

## Roadmap

See [SUIVI_DEV.md](SUIVI_DEV.md) for priorities, acceptance criteria and deferred features.
