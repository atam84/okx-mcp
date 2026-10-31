# ro-binance-mcp

A local [MCP](https://modelcontextprotocol.io) server that lets AI clients (Claude Code, Claude Desktop, Codex CLI and other MCP clients) **read** your Binance portfolio. It runs on your computer as a single binary for Linux, Windows or macOS, and talks only to `api.binance.com` and `fapi.binance.com`.

It can read the **Spot** and **Funding** wallets and value them in USDT, list your **open Spot orders**, show your **USDⓈ-M Futures** account, positions and open orders (including stop-loss and take-profit orders), and read your **trade history** for one Spot or Futures pair at a time. It cannot trade, place or cancel orders, transfer, withdraw, or change anything on your account, and it refuses to read anything unless Binance confirms the API key itself is read-only.

## Security model

- **Read-only, verified rather than assumed.** Before reading account data, the server calls `GET /sapi/v1/account/apiRestrictions` and refuses the key if *any* permission other than Reading is on: trading, transfers, withdrawals, margin, futures, options, and any permission flag Binance adds in future. A passing check is cached for 10 minutes; a failing one is re-checked on every call, so fixing the key on Binance takes effect without a restart.
- **Fixed endpoint allowlist.** The client can send exactly thirteen (method, path) pairs, each pinned to one host. On `api.binance.com`: `time`, `exchangeInfo`, `ticker/price`, `account`, `openOrders`, `myTrades`, `apiRestrictions` and `get-funding-asset`. On `fapi.binance.com`: `v3/account`, `v3/positionRisk`, `v1/openOrders`, `v1/openAlgoOrders` and `v1/userTrades`. The order endpoints are pinned to `GET`, which only lists open orders (the same paths with `DELETE` would cancel them), and the trade endpoints only list trades that have already filled. There is no code path for placing, changing or cancelling orders, transfers or withdrawals, and a test fails if the list changes.
- **Ed25519 keys preferred.** With an Ed25519 key, the private key is generated on your machine and Binance only ever sees the public key. Binance has deprecated HMAC keys; they still work here for existing setups.
- **Secrets stay local.** Keys live in the OS keychain (Windows Credential Manager, macOS Keychain, Linux Secret Service), or in environment variables set by your MCP client's config. They are never written to config files, logs or tool output. Error messages keep only the HTTP status and Binance's numeric code.
- **No proxies, no redirects, production hosts pinned.** `HTTPS_PROXY` is ignored, so credentials can't be routed through a proxy you didn't intend, and redirects are not followed.
- **Rate limits respected.** After an HTTP 429 or 418, all requests pause until Binance's `Retry-After`. Market data is cached (trading pairs for 1 h, prices for 15 s), so a chatty model can't burn your request weight.

**Privacy:** the AI client sends tool results to its model provider (Anthropic, OpenAI, …), so your holdings leave your machine once you ask about them. If you don't want amounts to leave, turn on **hide amounts**: the model then gets assets, prices and allocation percentages, but no quantities, values or totals.

## 1. Install

Build from source (Go 1.26+; the `go` command downloads the pinned toolchain automatically):

```bash
go build -trimpath -o ro-binance-mcp ./cmd/ro-binance-mcp
```

Or build every platform at once with `scripts/build.sh 0.1.0`, which writes `dist/<os>-<arch>/` and `dist/SHA256SUMS`.

Put the binary on your `PATH`:

- **Linux / macOS:** `install -m 755 ro-binance-mcp ~/.local/bin/`
- **Windows:** copy `ro-binance-mcp.exe` to a folder such as `%LOCALAPPDATA%\Programs\ro-binance-mcp\` and add that folder to your user `PATH`, or use the full path in the client config below.

## 2. Create a read-only API key

```bash
ro-binance-mcp setup
```

`setup` walks you through it:

1. **Ed25519 (recommended).** It generates a key pair and prints the public key. On Binance, go to **Account → API Management → Create API → Self-generated**, paste the public key, and leave **only "Enable Reading"** ticked. Then paste the API key Binance shows back into `setup`.
2. **HMAC (legacy).** Create a "System generated" key on Binance with only "Enable Reading", then paste the API key and the secret key.

`setup` asks Binance for the key's permissions and only saves the key, in the OS keychain, if it is read-only. If Binance allows it, also restrict the key to your IP address.

Check the key any time with `ro-binance-mcp status`; remove it with `ro-binance-mcp forget`.

> **Linux** needs a Secret Service (GNOME Keyring or KWallet, present on most desktops). On a headless machine, use the environment variables instead; see [Configuration without the keychain](#configuration-without-the-keychain).

## 3. Connect an AI client

### Claude Code (Linux, Windows, macOS)

```bash
claude mcp add --scope user --transport stdio ro-binance -- ro-binance-mcp serve
```

Or install it as a plugin from this repository's marketplace. The plugin expects `ro-binance-mcp` on `PATH` and a key stored with `setup`:

```bash
claude plugin marketplace add <github-owner>/<repo>    # or a local path to this folder
claude plugin install ro-binance@ro-binance-marketplace
```

### Claude Desktop (Windows, macOS)

Build the extension bundles with `scripts/build.sh 0.1.0 && scripts/package-mcpb.sh 0.1.0`, then open `dist/ro-binance-mcp-0.1.0-windows-amd64.mcpb` (or the build for your platform) in Claude Desktop. Its settings form asks for:

- **Binance API key**
- **Ed25519 private key file:** create one with `ro-binance-mcp keygen`, which writes `ed25519-private.pem` and `ed25519-public.pem` and tells you how to register the public key. Leave empty for HMAC keys.
- **HMAC secret key:** legacy keys only.
- **Hide amounts from Claude**

Claude Desktop is not available on Linux; use Claude Code there.

### Codex CLI

`~/.codex/config.toml`:

```toml
[mcp_servers.ro-binance]
command = "ro-binance-mcp"
args = ["serve"]
```

### Other MCP clients

Any client that launches local stdio servers works with:

```json
{ "mcpServers": { "ro-binance": { "command": "ro-binance-mcp", "args": ["serve"] } } }
```

**ChatGPT (web and mobile apps)** only connects to *remote* MCP servers over public HTTPS, so it cannot use this local server. Supporting it needs a hosted server with OAuth, which is a separate project.

## Tools

| Tool | What it returns |
|---|---|
| `get_portfolio` | Every asset across Spot and Funding: quantity per wallet, USDT price, USDT value, allocation %, sorted by value |
| `get_spot_balances` | Spot wallet, split into free and locked (in open orders) |
| `get_funding_balances` | Funding wallet, split into free, locked, freeze and withdrawing |
| `get_open_orders` | Open Spot orders across all pairs: side, type, limit/stop price, quantity, % filled, USDT value still unfilled, and distance from the current market price |
| `get_futures_positions` | USDⓈ-M Futures wallet and margin balance, margin ratio, open positions (direction, size, entry/mark/liquidation price, distance to liquidation, effective leverage, unrealized P&L and ROE) and open orders, including stop-loss, take-profit and trailing orders |
| `get_trade_history` | Filled trades of one pair (Spot or USDⓈ-M Futures), newest first: time, side, price, quantity, quote amount, fee and, for Futures, realized P&L. Includes a summary: buys and sells, quantities, volume-weighted average buy and sell prices, total fees and Futures realized P&L |
| `get_asset_price` | Current USDT price of one asset (public data; works even without a key) |
| `check_key_permissions` | What the configured key may do, and whether it is accepted |

How values are computed:

- Values are **estimates in USDT** (not USD) from Binance's last-traded prices, routed through at most three Spot markets. Stablecoins are never assumed to be worth exactly 1 USDT.
- Assets with no price route are listed in `unpriced_assets` and left out of the total, and `partial_valuation` is set.
- The maths uses exact rational arithmetic.

**Not read yet:** Margin, COIN-M Futures, Options, Simple Earn, Staking, Trading Bots, Copy Trading and sub-accounts. USDⓈ-M Futures are read by `get_futures_positions` but are not part of `get_portfolio`'s total. Spot cost basis and realized P&L are not computed; Futures realized P&L comes from Binance, per trade. Every result says so, so the model doesn't present a partial view as your net worth.

Since 2025-12-09 Binance keeps Futures stop-loss, take-profit and trailing orders in a separate Algo service, so `get_futures_positions` reads both `openOrders` and `openAlgoOrders`. If one of them fails, the result still includes positions and lists the problem under `warnings`.

**Trade history limits come from Binance.** Trades can only be read one pair at a time (pass `BTCUSDT`, not `BTC`); there is no "all my trades" endpoint. Without `start_date` you get the most recent trades (for Futures, Binance's default of the last 7 days). Binance serves a Spot period one day per request, so a Spot period can span at most 31 days (about 620 request weight). Futures periods are read in 7-day windows, and Binance keeps Futures trades for 3 months only: an older start date is moved forward, with a note in the result. Binance returns at most 1000 trades per request; if that limit is hit, the result is marked `incomplete`, so ask for a shorter period. The list shows at most `limit` trades (default 100, max 500), but the summary covers every trade found.

## Commands

```
ro-binance-mcp setup [-type ed25519|hmac] [-private-key-file PATH]
ro-binance-mcp status
ro-binance-mcp serve [-hide-amounts]
ro-binance-mcp keygen [-out DIR]
ro-binance-mcp snapshot [-format json|csv|both] [-out DIR]   # Spot balances to private files
ro-binance-mcp forget
ro-binance-mcp version
```

`snapshot` writes timestamped files that never overwrite earlier ones: the directory must be `0700` and each file is created `0600`.

## Configuration without the keychain

When these environment variables are set, they take precedence over the keychain:

| Variable | Meaning |
|---|---|
| `BINANCE_API_KEY` | API key |
| `BINANCE_PRIVATE_KEY_FILE` | Ed25519 private key, PKCS#8 PEM. On Linux and macOS it must not be readable by other users (`chmod 600`) |
| `BINANCE_API_SECRET` | HMAC secret key (legacy). Set this *or* the key file, not both |
| `RO_BINANCE_HIDE_AMOUNTS` | `true` to hide quantities and values from the model |

Set them in the MCP client's server config (`env` block), not in your shell profile.

## Troubleshooting

| Binance code | Meaning |
|---|---|
| `-2008` | API key not found: it was copied incompletely or has been deleted |
| `-2014` | API key format invalid |
| `-2015` | Wrong key, this IP isn't on the key's allowlist, or Reading is disabled |
| `-1022` | Signature rejected: the secret or private key doesn't match the API key |
| `-1021` | Clock skew: the server resyncs automatically; if it persists, check NTP |
| HTTP 429 / 418 | Rate limited or IP-banned: the server pauses until `Retry-After` |
| HTTP 451 / 403 | Regional or legal restriction. Binance.US accounts are not supported (separate exchange and API) |

If a tool says *"refusing to read account data"*, the key has a write permission enabled. Run `ro-binance-mcp status` to see which one, then turn it off on Binance (or create a new read-only key).

## Development

```bash
go test -race ./...        # unit tests; no network or real credentials needed
go vet ./...
```

The tests cover:

- **Binance client:** both signature types are verified by a mock HTTPS Binance server, and Ed25519 signatures are compared byte-for-byte with OpenSSL when it is installed. They also check the endpoint allowlist, that Futures requests go only to the Futures host, clock-drift resync, rate-limit pausing, and that error messages are redacted.
- **Permission gate:** Binance's own sample `apiRestrictions` response, which is *not* read-only, must be rejected.
- **MCP server:** a real MCP client session runs over in-memory transports.

Layout:

```
cmd/ro-binance-mcp/    CLI: serve, setup, status, keygen, snapshot, forget
internal/binance/      HTTP client, endpoint allowlist, signers, permission evaluation
internal/portfolio/    price graph and USDT valuation (exact rationals)
internal/credentials/  environment and OS-keychain storage
internal/mcpserver/    MCP tools, permission gate, caching
internal/export/       private JSON/CSV snapshot files
packaging/             Claude Code plugin, Claude Desktop (MCPB) manifest template
scripts/               cross-compilation and MCPB packaging
```

**Before publishing:** change the module path in `go.mod` (`ro-binance-mcp`) to your repository path, and add a LICENSE.

## Roadmap

- Simple Earn and Staking positions (endpoints not yet verified against Binance's docs)
- Mobile app, and a remote server so the ChatGPT apps and Claude mobile can connect
