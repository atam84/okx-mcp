# okx-mcp

[![CI](https://github.com/atam84/okx-mcp/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/atam84/okx-mcp/actions/workflows/ci.yml)
[![Security](https://github.com/atam84/okx-mcp/actions/workflows/security.yml/badge.svg?branch=main)](https://github.com/atam84/okx-mcp/actions/workflows/security.yml)
[![Release](https://github.com/atam84/okx-mcp/actions/workflows/release.yml/badge.svg)](https://github.com/atam84/okx-mcp/actions/workflows/release.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/atam84/okx-mcp?logo=go)](go.mod)
[![MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

**English** · [Français](README.fr.md) · [Source version 1.5.0-beta](cmd/okx-mcp/VERSION) · Linux, macOS and Windows · [MIT](#license)

**okx-mcp** is a local [Model Context Protocol](https://modelcontextprotocol.io) server and command-line application written in Go. Use it to inspect OKX markets, review account balances and positions, replay Spot strategies, generate local reports and run independent analysis plugins.

The server starts in **read-only mode (RO)** by default. Order management and leverage changes require additional settings and permissions. Simulations use fictional balances in both modes.

[Quick start](#quick-start) · [Install](#installation) · [Configure](#configuration-and-credentials) · [Connect](#connect-an-mcp-client) · [Commands](#commands) · [Tools](#mcp-tools) · [Security](#security-and-privacy)

[RO and RW](#ro-and-rw-modes) · [Architecture](#application-architecture) · [Plugins](#local-plugins) · [Create a plugin](#create-a-go-plugin) · [Create a skill](#create-a-skill) · [Build and test](#build-and-test) · [Development log](SUIVI_DEV.md)

[JSON configuration](#json-configuration) · [News analysis](#news-analysis) · [News commands](#news-commands)

For AI agents: [AI_README-eng.md](AI_README-eng.md) condenses the features, tools, order controls and plugins into one reference.

## RO and RW modes

Read-only (RO) and read-write (RW) describe what `serve` can do to an OKX account. These are descriptions of the modes. Use the flags below to select one at startup. Restart the client’s server process after changing them.

| Mode | Server settings | OKX key | What the server can do |
|---|---|---|---|
| RO without a key | `-enable-trading=false` | None | Public markets, simulations and approved local analyses |
| RO with an account | `-enable-trading=false` | Read only | Also inspect balances, orders, positions and fills. Private reads reject a key with Trade permission. |
| RW | `-enable-trading=true` | Read + Trade for writes | Register nine order tools. A Read-only key still cannot submit changes. |
| RW with leverage changes | RW plus a positive `-max-leverage N` | Read + Trade | Also register `set_leverage` for supported isolated linear swaps. |

**Environment and access mode are independent.** `-demo` selects the demo account and its credentials. In live mode, RW actions can affect real funds. `OKX_ENABLE_TRADING` and `OKX_DEMO` set defaults. Explicit flags take precedence. Choose one of these launch commands for a stdio client. The RW example uses demo funds.

```sh
okx-mcp serve -enable-trading=false
okx-mcp serve -demo=true -enable-trading=true
```

[Permission checks](internal/okx/permissions.go) reject Withdraw and unknown permissions. The server checks the key again before every write. Require confirmation of each specific action in your client. The server applies [risk controls](#order-controls) to new exposure. Plugin output never authorizes a trade.

**RO applies to the OKX account.** Commands can still write local files. Approved programs run with your operating system privileges. The mobile server has its own four public tools.

## Application architecture

One binary, four ways to run it. All of them share the same local files.

```mermaid
flowchart TD
    Client["MCP client"] -->|stdio| Serve
    Terminal["Terminal"] --> CLI
    Keys["OS keychain"] -.->|API key| Serve
    Keys -.->|API key| CLI
    Phone["Private client"] -->|HTTPS| Mobile["okx-mcp mobile<br/>4 public tools"]

    subgraph Run["okx-mcp"]
        Serve["serve<br/>MCP tools"]
        CLI["CLI commands"]
        Daemon["daemon<br/>collection and watch, no key"]
    end
    subgraph DB["SQLite"]
        Store[("live.db / demo.db<br/>candles, indicators, watch, journal, value")]
        News[("news.db<br/>headlines, prices, unlocks")]
    end

    Run <--> DB
    Run --> API["OKX client<br/>permission, write and risk checks"]
    Mobile -->|public data| API
    API <--> OKX(("OKX"))
    Run --> Manager["Plugin manager"]
    DB -.->|public data only| Manager
    Manager <-->|JSON stdio| Plugin["Approved plugin"]
```

- The [CLI](cmd/okx-mcp/) resolves options, [credentials](internal/credentials/) and paths. The [MCP server](internal/mcpserver/) registers tools for the selected mode. The optional [daemon](internal/daemon/) keeps public data up to date and runs the [watch](internal/watch/); it loads no key and cannot send an order.
- The [OKX client](internal/okx/) restricts REST routes and signs private requests. The [order book](internal/orderbook/) processes public WebSocket data. The [simulation engine](internal/simulation/) uses supplied or recorded inputs and needs no connection.
- The [plugin manager](internal/pluginmanager/) discovers packages, verifies compatibility and approval, and starts a process per request. The [Go SDK](sdk/go/README.md) handles protocol messages. A plugin gets no key, no database and no account data.
- The [built-in catalog](internal/mcpserver/skills.json) preserves 13 names for `run_skill`. Use `run_plugin` for additional plugins. The [analysis](skills/README.md) and [research](strategies/README.md) directories hold agent guides and reference material. The server scans only the configured plugin directory.

### Where data lives

Two SQLite databases hold the data. Credentials stay in the OS keychain; approvals, buckets and risk state are small files in the configuration directory.

| File | Content | Written by |
|---|---|---|
| `data/live.db`, `data/demo.db` | One [data store](#local-data-store) per environment: candles, [indicators](#stored-indicators), tickers, [watch list](#watch-list-and-events), and the private [order journal](#order-journal-and-results-by-strategy) and [value history](#value-and-money-in) | `serve`, `daemon`, CLI |
| `news/news.db` | [Headlines](#news-analysis), minute prices and the [unlock calendar](#token-unlock-calendar) | `news` commands, `daemon` |

```mermaid
flowchart LR
    subgraph W["Who writes"]
        D["daemon"]
        S["serve"]
        C["CLI"]
    end
    subgraph DB["live.db"]
        P["Public market data<br/>candles, indicators, tickers"]
        L["Watch list<br/>watch_entries, watch_events, watch_state…"]
        A["Private account data<br/>journal_*, equity_*, cash_flows"]
    end
    D --> P
    D --> L
    S --> P
    S --> A
    S -->|"-enable-watch-write"| L
    C --> P & L & A
    P -->|market.json or watch pass| X["Plugins"]
    L -->|their own state only| X
```

Account tables are filled by signed requests of `serve` and the CLI, never by the daemon, and never reach a plugin. To query these files yourself, see [reading SQLite directly](#reading-sqlite-directly).

## Quick start

[Public markets](#market-data-examples) · [Spot simulations](#spot-simulations) · [Account reports](#portfolio-buckets-and-local-reports) · [Mobile access](#mobile-access) · [Analysis catalog](#analysis-catalog) · [Troubleshooting](#troubleshooting)

From the repository root, use Go 1.26 or later with the toolchain specified in [go.mod](go.mod). Choose `okx-mcp.exe` on Windows.

```sh
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp version
./okx-mcp help
./okx-mcp automate -input examples/automation/dca.json
```

The last command simulates two purchases of up to 25 USDT each, printing a JSON line per decision and a summary. It needs no network, API key or keychain. The [example files](examples/) are relative to the checkout and ship separately from the binary.

## News analysis

The [news contract](sdk/go/news/article.go) records event, publication, receipt and availability times in Unix milliseconds. Replays use only information available at decision time. Text from publishers is untrusted data.

SQLite defaults to `~/.local/share/okx-mcp/news/news.db` on Linux. Set `OKX_NEWS_DB` to an absolute path to override it. Corrections append new revisions. Read-only queries do not create the database.

List allowed public feeds with `go run ./cmd/news-collector -sources`. The standalone collector refuses custom URLs, redirects and responses over 4 MiB.

`go run ./cmd/news-collector -source okx -pages 2` fetches [OKX announcements](https://www.okx.com/docs-v5/en/) without authentication. Use 1–20 pages. Historical imports become visible at ingestion, never retroactively at publication.

Use `-source solana` for [Solana status](https://status.solana.com/history.rss) or `-source fed` for [Federal Reserve news](https://www.federalreserve.gov/feeds/press_all.xml). `go run ./cmd/news-collector -calendar < events.json` takes a JSON array with `title`, HTTPS `url`, `published` and `event` (RFC 3339). Calendar links are never fetched.

Exact normalized headlines within 24 hours are grouped by scheduled event time. Distinct hostnames do not establish independent confirmation.

[Asset matching](sdk/go/news/assets.go) recognizes more than 100 uppercase tickers and unambiguous project names as whole words, so `TOP` never matches `OP`. In a pair such as `FIL/USDC` or `BTC-USDT-SWAP`, only the base is assigned, even when it is unknown. The quote counts only if the headline names it elsewhere. Tickers you request with `-asset`, `portfolio` or MCP `assets` are also recognized, including glued names such as `PNUTUSDT`. Words that are also common acronyms, such as `IP`, `ZK` or `NOT`, match only in these two cases. Other assets remain unassigned.

English [classification rules](sdk/go/news/classify.go) report matched words. Negation, uncertainty and conflicting tones suppress directional labels. These are heuristics, not probabilities.

[news-impact-analyzer](plugins/news-impact-analyzer/README.md) relates an available article to an optional pair of observed prices. `REVIEW` flags an item for inspection. It never issues an order.

`go run ./cmd/news-collector -prices ADA-USDT` stores up to 100 confirmed one-minute closes per pair with volumes and BTC-USDT as benchmark. Use `-before-ms` for older windows. Only simultaneous closes are paired.

[news-event-backtester](plugins/news-event-backtester/README.md) enters at the first minute close strictly after availability. It rejects missing minutes and future exits. `cost_bps` covers fees, half spread and estimated slippage per side. `volume_change` is a fraction.

Optional `history` contains up to 100 ordered, non-overlapping samples with `available_ms` and `points`. The plugin applies identical costs and horizons, reports median and mean net returns, positive counts and mean excess, and flags fewer than 30 samples. This flag is descriptive only.

[news-market-strategy](plugins/news-market-strategy/README.md) compares holding against selling 25%, 50% or 100% at the current price. You supply a hypothetical future price. The remainder is marked at that price without liquidating it.

Portfolio matching uses holding symbols and the base asset of derivatives. Results contain public event metadata only. A query searches up to 10,000 articles and reports truncation.

For rotation, supply `alternative` with `asset`, `price` and `future`. The model buys the alternative immediately after selling. Reentry instead repurchases the original asset at its hypothetical future price. Both paths charge costs on each trade.

`go run ./cmd/news-collector -source okx -watch 5m -count 3` emits new observations as JSON lines. The first poll includes newly imported history. A count of zero runs until interrupted. Source errors stop the watch.

### News commands

`sync`, `sync-prices` and `alerts` fetch public data. Set `common.news-db` in your JSON file, or pass `-news-db`. `-since-ms` and `-as-of-ms` use availability, the local receipt time. A first sync therefore makes the whole imported history recent. Use `-published-since-ms` for a publication window, and `-published-before-ms` (exclusive) with the last `published_ms` to page back. Results list the most recently published events first, and `-limit` keeps those. `calendar` lists the nearest scheduled event first. `portfolio` reads a local dashboard snapshot. `news impact`, `news backtest` and `news compare` accept `-input FILE` via the approved plugin runner.

```sh
okx-mcp news sources
okx-mcp news sync -source okx -pages 2
okx-mcp news sync -source solana
okx-mcp news sync-prices -pair ADA-USDT
okx-mcp news prices -pair ADA-USDT
okx-mcp news latest -asset ADA,SOL
okx-mcp news history -asset SOL -limit 50
okx-mcp news history -asset SOL -published-since-ms 1764547200000
okx-mcp news search -query upgrade
okx-mcp news calendar
okx-mcp news portfolio -input examples/account.json
okx-mcp news alerts -source okx -watch 5m -count 2
okx-mcp news unlocks -asset STRK -days 14
```

MCP reads local data through `get_latest_news`, `get_asset_news`, `search_news`, `get_news_history`, `get_news_prices`, `get_portfolio_news` (supply `assets`), `get_news_alerts` and `get_token_unlocks` ([unlock calendar](#token-unlock-calendar)). They accept the same `published_since_ms` and `published_before_ms` bounds. `since_ms` remains the availability time used by `get_news_alerts`. `get_news_impact`, `backtest_news_event`, `get_event_statistics` and `compare_news_scenarios` require the corresponding approved plugin. Use `get_plugin_schema` and pass its input object as `data`. These plugins also support `run_plugin`. The 13-entry legacy skill catalog remains separate.

`okx-mcp news dashboard -out review.html` writes a new, private HTML file. It includes publication and receipt times, evidence and external links. The page loads no remote resources.

`scripts/ci/test-news.sh` runs an offline [fictional SOL incident](examples/news/sol-impact.json) and compares [hypothetical outcomes](examples/news/sol-scenarios.json). A separately defined paper plan exercises partial fills, expiry, fees and replay. News cannot submit orders.

**Offline replay example.** After installing and approving the relevant plugins, run the synthetic fixtures from the repository root. For an observed event, use the article’s availability time as `available_ms`, supply the closes from `news prices` as `points` and set `as_of_ms` to the evaluation cutoff. The entire window must be present. Data first imported today cannot support a simulated decision yesterday.

Each of the three news plugins (news-impact-analyzer `1.0.1-beta`, the other two `1.0.0-beta`) includes an English `SKILL.md`. They use headlines without fetching full articles. Observed association does not establish causality. Outputs do not measure publisher reliability or the probability of a profit.

```sh
okx-mcp news impact -input examples/news/sol-impact.json
okx-mcp news backtest -input examples/news/event-window.json
okx-mcp news compare -input examples/news/sol-scenarios.json
```

### Token unlock calendar

okx-mcp fetches no unlock feed: no free public source with clear terms of use was found. Import a calendar per source instead, as JSON or CSV, then read it with `okx-mcp news unlocks` or the `get_token_unlocks` tool:

```sh
okx-mcp news import-unlocks -file unlocks.csv -source tokenomist-2026-12
okx-mcp news unlocks -asset STRK,HYPE -days 14
```

- **CSV**: a header with `asset`, `time` (RFC 3339 or `YYYY-MM-DD`, UTC), and `quantity` (tokens) or `pct_circulating` (percent of the circulating supply: `1.5` means 1.5 %). `category` and `source` are optional.
- **JSON**: `{"source":"…","covers_from":"…","covers_until":"…","unlocks":[{"asset":"STRK","time":"2027-01-15","quantity":127000000,"pct_circulating":3.1,"category":"team"}]}`.

How imports and reads work:

- A file holds one source. It covers the period from its first to its last event, or the `covers_from` and `covers_until` given.
- A new import of the same source replaces that source's events in the period it covers.
- A query looks from one day before the start to `days` after it. `checked` is true when an imported source covers the whole window. Otherwise an empty list proves nothing.

Conflicts and storage:

- An unlock is marked `conflict` when another source tracks the same asset, covers that date, and either reports it more than 5 % apart (within two days) or does not report it. Both versions are kept, and neither is chosen silently.
- The first import upgrades the news database to schema 3 with two tables, `unlocks` and `unlock_sources`. Before that, news collection keeps schema 2. A binary before 1.1.0-beta refuses schema 3.
- Plugins that declare `unlocks` in their [data requests](#market-data-for-plugins) receive the unlocks of their instruments and `unlocks_checked`.

## JSON configuration

Use `okx-mcp serve -config /absolute/path/okx.json` or set `OKX_CONFIG_FILE` to a trusted file. No file is loaded implicitly. Place the option after the command, action and optional ID. Explicit flags override environment settings, then command settings, then `common` and built-in defaults. Paths inside the file follow CLI rules. Keep credentials in the OS keychain or environment. Enabling trading in a trusted configuration has the same effect as the CLI flag.

```json
{"common":{"demo":true},"serve":{"enable-trading":false,"hide-amounts":true},"scan":{"pairs":"ADA-USDT,SOL-USDT","interval":"1m","count":1}}
```

Generate a [demo template](examples/config/okx.json) in a new file and validate it offline. `options` lists every supported key and type. `validate` checks structure, names and types. Commands check their own value ranges and mode combinations. Use strings for durations, prices and quantities. The example sets `plugins install.dry-run` to true. Remove that setting or pass `-dry-run=false` for an actual installation.

```sh
okx-mcp config example > my-okx.json
okx-mcp config options
okx-mcp config validate -config my-okx.json
okx-mcp config paths -config my-okx.json -json
```

The generated file covers `common` and 31 command and action sections. Empty `config-dir`, `plugins-dir` and `news-db` values keep the OS defaults. Use absolute paths to override them. Only `plugins install.from` supports the literal `${PWD}/` prefix for the current working directory. `setup`, `status` and `forget` explicitly target demo accounts. Adjust these three settings separately if needed.

To create an offline dashboard, use the template above from the repository root in a fresh workspace. Choose new output paths if files under `state/` already exist. Mobile mode requires your own TLS files and private token.

```sh
mkdir -p -m 700 state
okx-mcp equity -config my-okx.json
okx-mcp alerts -config my-okx.json
okx-mcp dashboard -config my-okx.json
```

<a id="1-install"></a>
## Installation

**Install this revision from source.** [VERSION](cmd/okx-mcp/VERSION) identifies the source tree. If the requested version has no matching [GitHub release](https://github.com/atam84/okx-mcp/releases), build it locally. The project does not publish to the GitHub Packages registry.

### Build from source

Pick the executable for the machine that runs the MCP server. The [build scripts](#build-and-test) produce these files.

| System | x86-64 | ARM64 |
|---|---|---|
| Linux | `dist/linux-amd64/okx-mcp` | `dist/linux-arm64/okx-mcp` |
| macOS | `dist/darwin-amd64/okx-mcp` | `dist/darwin-arm64/okx-mcp` |
| Windows | `dist/windows-amd64/okx-mcp.exe` | `dist/windows-arm64/okx-mcp.exe` |

On Linux and macOS, [deploy from source](scripts/README.md#deploy-okx-mcp-from-source) with Go and Bash. The script builds only for the local machine. Preview the destination before replacing the shared executable.

```sh
scripts/deploy.sh --dry-run
scripts/deploy.sh
"$HOME/.local/bin/okx-mcp" --version
```

Set the executable’s absolute path in each MCP client and restart those clients. Run `scripts/deploy.sh --rollback` to restore the backup. Install [plugins separately](#local-plugins).

Expect `1.5.0-beta`. When migrating from 0.4.0, update trading clients to provide an approved entry plan and handle drawdown refusals.

The Claude Code plugin remains at `1.0.0-beta`. It and the Go plugins are versioned independently of the core.

### Install a release

In the extracted bundle, `./install.sh --rollback` swaps the managed `current` and `previous` links. `./uninstall.sh` removes those links and retains the version directories and your settings. Both accept `--dry-run` and the same `--prefix`. Update your client’s plugin path after switching versions.

On Linux or macOS, run `./install.sh --all --dry-run` inside the verified extracted directory. Remove `--dry-run` to create an isolated installation under `~/.local/share/okx-mcp/portable`, or specify a new absolute directory with `--prefix`. Choose `--core-only`, `--plugins-only` or `--plugins count-samples,technical-analyst` for a subset. `--upgrade` creates a new selection from scratch. Use `current/bin/okx-mcp` for the server and set `OKX_PLUGINS_DIR` to the printed physical release directory plus `/plugins`. Review each plugin before approval. This installer leaves the shared CLI untouched.

After verifying the downloaded archive, extract it and check `SHA256SUMS` inside `okx-mcp/` with `sha256sum -c SHA256SUMS` or `shasum -a 256 -c SHA256SUMS`. The internal `manifest.json` lists the core version, host platform and plugin versions, protocols and executable digests. `docs/okx.json` is a demo configuration.

The [release file list](scripts/ci/release-files.sh) for version 1.5.0-beta has 16 entries. Six portable archives cover Linux, macOS and Windows on amd64 and arm64. Four native Linux packages and four MCPB bundles install the core. The remaining two files are `SHA256SUMS` and `sbom.cdx.json`. The 1.0.0-beta.1 release retains separate plugin ZIPs.

When a release is available, use the matching [GitHub release](https://github.com/atam84/okx-mcp/releases) and the installer from the same revision. Choose a Linux or macOS `tar.gz`, a Windows ZIP, or a native Linux DEB or RPM. Download `SHA256SUMS` alongside the file and verify its provenance before installing. The native packages install under `/usr/bin`. A copy under `~/.local/bin` can take precedence in `PATH`. Check `command -v okx-mcp` before switching methods.

For a portable Linux amd64 installation from a verified release, set `VERSION` to the published version without the leading `v`. Run these commands from the repository with the downloads in the current directory.

```sh
gh attestation verify SHA256SUMS --repo atam84/okx-mcp &&
scripts/install.sh "okx-mcp-${VERSION}-linux-amd64.tar.gz" "$HOME/.local/bin"
"$HOME/.local/bin/okx-mcp" --version
```

Portable archives contain the server in `okx-mcp/bin/` and the platform’s plugin packages in `okx-mcp/plugins/`. The installer checks the SHA-256 digest and target, replaces only the executable, and saves one previous version. Use `scripts/install.sh --rollback "$HOME/.local/bin"` to restore it. Restart the MCP client manually. Existing credentials, mode flags and plugin approvals are unchanged. On Windows, compare the ZIP hash with the verified list using `Get-FileHash` and keep the current executable before replacing it.

<a id="2-create-an-api-key"></a>
## Configuration and credentials

```sh
okx-mcp config paths
okx-mcp --config-paths -json
okx-mcp config paths -demo
```

These commands resolve paths without opening the keychain, contacting OKX, creating files or parsing client configuration. Some reported paths may not exist yet.

| Item | Typical Linux location |
|---|---|
| Shared executable | `~/.local/bin/okx-mcp` |
| Codex | `~/.codex/config.toml` or `$CODEX_HOME/config.toml` |
| Claude Code project registration | Project entry in `~/.claude.json` |
| Plugin approvals | `~/.config/okx-mcp/plugins.json` |
| Plugin packages | `~/.local/share/okx-mcp/plugins/` or `$XDG_DATA_HOME/okx-mcp/plugins/` |
| Portfolio split and risk history | `~/.config/okx-mcp/buckets.json` and `~/.config/okx-mcp/risk/` |
| Local data store | `~/.local/share/okx-mcp/data/live.db` and `demo.db` (`-data-dir`, `OKX_DATA_DIR`): candles, ticker snapshots, the order journal and the value history, see [Local data store](#local-data-store) |
| Public caches | `~/.cache/okx-mcp/books/` with live and demo data separated; `~/.cache/okx-mcp/candles/` is the candle cache of earlier versions, imported into the data store |
| Credentials | OS keychain service `okx-mcp`, entry `live` or `demo` |

An absolute `-config-dir` overrides `OKX_CONFIG_DIR` and the OS default. The application does not load a global `config.yaml`. Changing directories moves no data, keys or caches. **Preserve the entire `risk/` directory when moving an account configuration.** An empty directory starts a new equity peak. Use the same directory across clients to share this history.

### Account keys

Use separate keys for demo and live accounts. For RO private access use a key with **Read only**. The following commands prompt for a demo key, check its permissions, save it in the OS keychain and show its status.

```sh
okx-mcp setup -demo
okx-mcp status -demo
```

The keychain uses Secret Service on Linux, Keychain on macOS or Credential Manager on Windows. `forget -demo` removes the local demo entry. Revoking a key at OKX is a separate action. Keep secrets out of chat, source control and plugin requests.

OKX deletes a key with Trade permission and no IP allowlist after 14 days without use, and does not report when a key was last used. okx-mcp therefore records each successful signed request in `keys/` under the configuration directory, in a file named after a hash of the environment and key. `status` and `check_key_permissions` show the use recorded before the current check and, for such a key, the estimated expiry with `key-expiry-soon` from three days before it. Calls from other programs are not counted, so the estimate errs early. `okx-mcp status -offline` reads only that record, assumes a Trade key without IP allowlist and exits with an error on a warning, which suits a daily scheduled check. Use the same `-config-dir` as `serve`.

<a id="configuration-without-the-keychain"></a>
### Environment variables

Run `okx-mcp help env` to list supported names. Boolean true values are `1`, `true` and `yes`. Flags override environment defaults.

| Variables | Meaning |
|---|---|
| `OKX_API_KEY`, `OKX_API_SECRET`, `OKX_API_PASSPHRASE` | Provide all three together. They take precedence over the keychain. |
| `OKX_DEMO`, `OKX_ENABLE_TRADING` | Select demo credentials and enable order tools independently. Both default to false. |
| `OKX_MAX_ORDER_USDT` | Default estimated order cap, 1,000 USDT |
| `OKX_HIDE_AMOUNTS` | Mask account amounts in `serve` and block account dashboard exports |
| `OKX_CONFIG_DIR`, `OKX_PLUGINS_DIR` | Separate absolute paths for configuration and installed programs |
| `OKX_BUCKETS_FILE` | Override the allocation file. An explicit `buckets -file` option takes priority. |
| `OKX_DATA_DIR` | Directory of the local data store, `live.db` and `demo.db` |
| `OKX_BOOKS_DIR`, `OKX_CANDLES_DIR` | Public order book captures, and the candle cache of earlier versions |

<a id="3-connect-an-ai-client"></a>
## Connect an MCP client

The client starts `serve` locally and exchanges MCP messages over stdin and stdout. A server started manually waits for those messages. Multiple clients can share the same binary and select different flags. Restart each server process after replacing the binary.

### Claude Code

```sh
claude mcp add --scope user --transport stdio okx -- okx-mcp serve -enable-trading=false
```

Alternatively, the [Claude Code integration](packaging/claude-code-plugin/) looks up `okx-mcp` on the path and launches `serve`. Install it from the repository root.

```sh
claude plugin marketplace add .
claude plugin install okx@okx-mcp-marketplace
```

### Claude Desktop

Open the `.mcpb` bundle for your system and architecture. The four Windows and macOS extensions contain the core only. Their form accepts the three OKX credentials, demo mode, optional trading, an order limit and amount masking. Install and approve analysis plugins separately. This configuration leaves mobile serving off.

### Codex CLI

In `~/.codex/config.toml`, replace the example absolute path with your own.

```toml
[mcp_servers.okx]
command = "/home/your-user/.local/bin/okx-mcp"
args = ["serve", "-enable-trading=false"]
```

### Other stdio clients

```json
{ "mcpServers": { "okx": { "command": "okx-mcp", "args": ["serve", "-enable-trading=false"] } } }
```

### Live and demo side by side

To try a strategy for a few weeks without real funds, register a second server on the demo account next to the live one. Store a separate demo key first with `okx-mcp setup -demo`. Each process reads only the key of its environment, and the client prefixes tools with the server name, so `okx` and `okx-demo` stay distinct. Set `-demo` explicitly on both so that `OKX_DEMO` cannot switch the live entry.

```sh
claude mcp add --scope user --transport stdio okx -- okx-mcp serve -demo=false -enable-trading=false
claude mcp add --scope user --transport stdio okx-demo -- okx-mcp serve -demo=true -enable-trading=true -max-order-usdt 100
```

Other clients can start from [`examples/clients/live-and-demo.json`](examples/clients/live-and-demo.json). Candle and order book caches, drawdown peaks and keychain entries are already separate for demo and live. Both servers share the bucket split, the refusal log (each line records `demo`) and plugin approvals. To separate the buckets as well, give the demo server its own `-config-dir`, then approve its plugins there.

For a native client on a private network, see [mobile access](#mobile-access).

<a id="security-model"></a>
## Security and privacy

- The server checks `GET /api/v5/account/config` before private access. Positive read checks are cached for ten minutes. The CLI’s `status`, `snapshot` and initial `buckets set` reads can accept a Trade key using a client that cannot send orders. A successful `status` check does not guarantee RO server access. `archive`, `equity -record` and `dashboard -account` require a Read-only key.
- The REST client allows selected paths on `openapi.okx.com` and rejects redirects. The deposit and withdrawal histories are read with signed GETs for the [value history](#value-and-money-in); only the currency, amount, time and state are decoded, never addresses or transaction IDs. The public `books` channel uses `ws.okx.com` or the demo endpoint `wspap.okx.com`. The server does not offer withdrawals, transfers, Earn subscriptions, subaccount administration or account mode changes.
- Your MCP client may transmit data to its model provider. `serve -hide-amounts` keeps prices and percentages visible. Order confirmations and simulation inputs can still contain quantities. Protect exports, local journals and HTML reports.
- The core passes a minimal environment to plugins. Approved executables retain your OS access to files and networks. Only run programs you trust.

## Commands

Run `okx-mcp help` for an overview, `okx-mcp help serve` for server flags, or `okx-mcp help buckets set` for a nested command. The examples below omit the leading `okx-mcp`.

| Command | Purpose |
|---|---|
| `serve`, `mobile` | Start local stdio or a separate private HTTPS endpoint |
| `books -instrument BTC-USDT -updates 0` | Read one public snapshot. Use `-record` or `-replay` for streams. |
| `scan -pairs BTC-USDT,ETH-USDT -count 1` | Screen public Spot liquidity once |
| `alerts -rules FILE -state FILE` | Track price crossings locally. Use `-replay FILE` offline. |
| `backtest -input FILE` | Replay a strategy. Add `-dashboard FILE` for HTML. |
| `backtest ladder -instrument OP-USDT` | Backtest a [tier ladder](#ladder-backtest) on public candles |
| `paper -journal DIR` | Replay a simulated journal. Add `-input FILE` to append events. |
| `automate -input FILE` | Simulate DCA, grids or rules. `-watch` with `-count` polls public quotes. |
| `plugins list`, `config paths` | Inspect installed packages and configuration paths |
| `setup`, `status`, `forget` | Save, check or remove a local key. `-demo` selects demo credentials. |
| `snapshot` | Export Trading balances as JSON and CSV to `./private-exports` or `-out DIR` |
| `buckets show`, `buckets set` | Read or change the local portfolio split. Both accept `-file PATH`. |
| `archive -file FILE` | Sync fills. `-show` reads the existing file offline. |
| `journal [show\|sync\|pnl\|label]` | Read the [order journal](#order-journal-and-results-by-strategy) and its results by strategy, or tag past orders in it |
| `value [report\|record\|flows\|import]` | Follow the [account's value against the money put in](#value-and-money-in), by day or month. Every action reads the account with the stored API key (Read is enough), `import` included; only `report -offline` runs without it |
| `reconcile [-file FILE] [-fix-journal]` | [Compare](#reconcile-open-orders) expected open orders with OKX. Exits with an error when anything differs. |
| `daemon [run\|status]` | Keep public candles, their indicators, tickers and news up to date, and run the watch list. See [collector daemon](#collector-daemon). |
| `data [stats\|verify\|import\|backfill\|export\|prune\|vacuum]` | Maintain the [local data store](#local-data-store) |
| `indicators [show\|update\|rebuild\|export]` | Read or compute the [indicators](#stored-indicators) of the stored candles |
| `watch [list\|add\|remove\|pause\|resume\|ack\|events\|changes\|once\|wait\|serve\|add-from-scan]` | Keep a [watch list](#watch-list-and-events) and record events without a key. `once` and `wait` exit with 3 when an action event appeared, `wait` with 4 when the watch is blind. |
| `equity -file FILE` | Read the equity series. Use `-record`, `-input` or `-svg` to append, import or plot. |
| `dashboard -out FILE` | Create a private HTML report from `-input FILE` or `-account` |
| `help env`, `version` | Show environment options or the build version |

<a id="tools"></a>
## MCP tools

The local server registers **55 non-trading tools**. The RW options add nine order tools and optionally one leverage tool. `-enable-watch-write` adds four tools that change the local [watch list](#watch-list-and-events) only. Registration and permission to perform a particular call are separate checks.

### Account and portfolio

| Tools | Results |
|---|---|
| `check_key_permissions` | Key permissions, acceptance and account modes |
| `get_portfolio` | Trading, Funding and Simple Earn Flexible balances by asset, estimated USDT value and allocation |
| `get_trading_balances`, `get_funding_balances` | Available and frozen balances, Trading equity and average Spot cost, Funding valuation |
| `get_order`, `get_open_orders` | One order by ID, or ordinary and algorithmic open orders |
| `get_positions`, `get_leverage` | Derivatives exposure, margin, liquidation and isolated leverage limits |
| `get_fee_rates` | Maker and taker fees of the account for a Spot pair or linear perpetual, in basis points |
| `get_trade_history` | Recent fills and summaries by market or instrument |
| `get_buckets` | Long-term and trading allocations, unassigned assets and weekly trading results |
| `get_order_journal`, `get_strategy_pnl` | The [order journal](#order-journal-and-results-by-strategy) with tags, reasons, links and fills, and the results by strategy |
| `reconcile_orders` | [Missing, unexpected and different open orders](#reconcile-open-orders), and fills the journal lacks |
| `get_equity_report` | [Value, money in, result, market part and trading part](#value-and-money-in), by day or month |
| `watch_list`, `get_watch_events` | The [watch list](#watch-list-and-events) and the events of its passes, after a cursor. No key needed. |
| `watch_add`, `watch_remove`, `watch_pause`, `ack_watch_event` | Only with `-enable-watch-write`: change the local watch list or acknowledge events. Every change is logged. |

The valuation uses last Spot prices and up to three conversion steps. Stablecoins have no assumed USDT parity. Debts reduce value. Check `partial_valuation`, `unpriced_assets` and warnings about unavailable data. Other Earn products, staking, bots, copy trading and subaccounts are outside the total.

Trade history covers up to three months and fetches up to 1,000 fills. The view defaults to 100 rows and allows up to 500. Summaries use all fetched rows. Narrow the window or select an instrument if `incomplete` is true.

### Public markets

| Tools | Results |
|---|---|
| `get_asset_price`, `get_instrument` | USDT price and conversion path, tick, lot, minimum size and contract metadata |
| `get_funding_rate`, `get_open_interest` | Perpetual funding forecast, settlement times, realized rates, open interest and history |
| `get_order_book`, `analyze_order_book` | Up to 400 levels per side, depth, spread, weighted execution price and estimated slippage |
| `get_candles`, `analyze_spot_regime` | Closed Spot candles, regime and BTC context |
| `get_spot_movers`, `scan_spot_liquidity` | 24-hour gainers and losers, volume, spread and size filters |
| `get_spot_indicators`, `get_spot_levels` | RSI, EMA, MACD, ATR, Bollinger bands, support and resistance |
| `get_indicator_history` | The same [indicators](#stored-indicators) for up to 500 closed candles, with their crossings |

### Local plugins, analyses and simulation

| Tools | Results |
|---|---|
| `list_plugins`, `refresh_plugins` | Inspect or reload the catalog without approving or running code |
| `get_plugin_info`, `get_plugin_help`, `get_plugin_schema` | Manifest, usage guide, example and input/output schemas |
| `run_plugin` | Run a locally approved executable with `id` and `data`. A plugin that declares [market data](#market-data-for-plugins) gets it from the server first |
| `list_skills`, `run_skill` | Inspect or run one of the [13 named analyses](#analysis-catalog) using `name` and `data` |
| `calculate_spot_profitability` | Estimate a round trip after costs |
| `simulate_spot_portfolio`, `simulate_spot_orders` | Model asset balances, orders, partial fills and risk controls in memory |
| `backtest_spot` | Replay a Spot strategy chronologically and compare outcomes |
| `backtest_ladder` | Backtest a [tier ladder](#ladder-backtest) on one pair's public candles, per step and per half period |

### Optional RW tools

| Tool | Scope |
|---|---|
| `place_order` | Spot or linear perpetual market, limit, post-only, FOK or IOC orders |
| `amend_order` | Change price or total quantity, including previous fills |
| `cancel_order` | Cancel an ordinary order |
| `place_trailing_stop` | Protect a cash Spot holding or reduce a position |
| `place_trigger_order` | Submit a standalone conditional order |
| `place_batch_orders` | Validate 1–20 orders and inspect each response |
| `place_tp_sl` | Protect a position or an unborrowed cash Spot holding |
| `cancel_algo_order` | Cancel an algorithmic order |
| `close_position` | Close a perpetual or dated futures position in full |
| `set_leverage` | Change isolated swap leverage with a positive configured ceiling and separate confirmation |

### Order controls

Confirm the environment, instrument, side, size, price and estimated value with the user. Do not grant permanent client approval to order tools. The server checks lots, minimums, tick sizes and protection direction. Spot sizes use base currency except that a market buy can specify `size_unit: quote`. Swaps use contracts. New inverse, dated futures, option and MARGIN orders are unsupported. Account mode affects whether Spot uses cash or cross margin. Cross margin can involve borrowing.

| Setting | Default | Scope |
|---|---|---|
| `-max-order-usdt` | 1,000 USDT | Each Spot order and each perpetual order that may increase exposure |
| `-max-risk-usdt` | 5 USDT | Estimated loss per entry or aggregate batch |
| `-max-drawdown-bps` | 500 bps | Suspend additional exposure at a 5% decline from the observed Trading equity peak |
| `-max-leverage` | 0 | Leverage changes disabled |
| `-budgets FILE` | none | [Budgets by strategy](#budgets-by-strategy) for Spot buys |

New entries, conditional entries, each entry in a batch and amendments that may increase risk require an approved `plan`. Supply `reason`, `max_size`, `invalidation_price`, `cost_bps` and `budget_usdt`. The estimated loss combines the distance to invalidation and round-trip costs. The plan does not create a stop or guarantee a maximum realized loss. The server checks the total estimated risk of a batch. Never split orders to bypass a limit.

The [plan-builder](plugins/plan-builder/README.md) plugin computes such a plan offline with the same estimate, from the price, size, lot, tick and stop or, for a buy-back without a stop, an invalidation estimated below the price. It reduces an entry that exceeds the cap instead of splitting it and returns `NO_PLAN` when no plan fits. Start `cost_bps` from `get_fee_rates`.

A Spot buy that closes an executed Spot sell can name the sale's OKX order ID in `closes` instead of a `plan`, with `place_order` or `place_trigger_order`. The server reads the sale on OKX: it must be a Spot sell of the same pair on the same account, with an execution, updated less than 90 days ago (the depth of the OKX order history), and any fee paid in the quote currency. All the buys that close one sale may cost at most its proceeds net of fees. The bound is on value, not quantity, so a buy-back at a lower price may return more coins than were sold. The server records each closing buy in a ledger per account under `risk/closes/` before sending it, and reads the earlier ones on OKX: what a buy spent plus what remains open counts, a buy canceled without a fill counts for nothing, and a stop-buy keeps its whole value reserved. A market closing buy must be sized in the quote currency (`size_unit` `quote`) so its cost is known. The per-order limit and the drawdown block apply unchanged. `closes` is refused in a batch, and enlarging a closing buy with `amend_order` requires a plan. Refusals are recorded in `risk/refusals.jsonl` with the reason `closes`. The ledger links each buy to its sale for later accounting by strategy.

The server checks Trading `totalEq` at entry checks and persists the peak by account and environment. Deposits and withdrawals affect that reference. A missing or stale balance, an unreadable peak or a busy lock blocks new exposure. Existing orders remain unchanged. Cancellations, closes and guaranteed reductions have separate checks. Local entry refusals are recorded under `risk/refusals.jsonl`.

`okx-mcp risk show [-demo]` compares the stored peak with current Trading equity after a read-only key check and prints the floor, the drawdown in basis points and whether entries are suspended. Pass the same `-max-drawdown-bps` as `serve`. `-offline` lists stored peaks without contacting OKX. After a withdrawal, `okx-mcp risk rebase [-demo]` prints the proposed change and stops. Rerun it with `-confirm` on the command line to replace the peak with current equity and append the change to `risk/rebase.jsonl`. A configuration file cannot supply `-confirm`, and the MCP server never lowers the peak.

For isolated leverage changes, read `get_leverage` first. Confirm environment, instrument, position side, current and target leverage. The request must match the current leverage and stay within both local and instrument limits. An unchanged target sends no write.

Each call submits at most one modifying request. After an uncertain response check `get_order`, `get_open_orders` or `get_leverage` before considering another action. Reconcile batch results by client ID. Never retry a partially accepted batch in full.

### Order journal and results by strategy

Every order tool takes an optional `tag`, such as `T-ARB-4`, `F-SOL-12` or `G-ETH`: letters, digits, `-`, `_` or `.`, up to 48 characters. The strategy is the part before the first `-`. The full tag is kept in the local order journal, which is the reference. OKX receives only its letters and digits, cut to 16 (`T-ARB-4` becomes `TARB4`), as a marker visible in the OKX app. The journal lives in the [local data store](#local-data-store) of the environment, filed under the same account fingerprint as `risk/`. It is never pruned.

Before sending an order, the server writes its intent to the journal: client ID, tag, `plan` and its reason, the `closes` link, size and price. It then records OKX's answer, amendments and cancellations. If the journal cannot be written (disk full, store busy or unreadable), an order that opens or adds to a position is refused with the reason `journal` in `risk/refusals.jsonl`. On Spot every buy opens or adds, so it waits for the journal, including a buy-back that names a sale in `closes` and a stop-buy. A reduction (a reduce-only stop included), a TP/SL from `place_tp_sl`, a cash Spot sale (a stop-sell included), `close_position` or a cancellation still goes through: the failure is noted in the result and in `risk/journal-errors.jsonl`, and the next sync reads the order from OKX. A TP/SL attached to an order receives a client ID derived from the order's, so its fills inherit the order's tag. An order created by a trigger or other algo order inherits that order's tag.

`get_order_journal` and `get_strategy_pnl` first sync the journal with OKX, using signed read requests only: open orders, open algo orders, completed orders of the last three months (`orders-history-archive`), fills, and the `closes` ledger of `risk/closes/`. With `offline`, they read the journal as stored. `get_order_journal` filters by tag (`T-ARB-*` for a prefix), strategy, instrument, state and period. With `detail`, it adds each order's events and fills. An algo order that is no longer pending becomes `triggered` when an order names it, and `ended` otherwise, because OKX's history does not say whether it was canceled or expired. A TP/SL or OCO shows both legs, `take_profit_trigger` and `stop_loss_trigger` with their order prices (`-1` is a market order), as does a regular order with an attached TP/SL. `trigger_price` repeats the stop-loss trigger. An order journaled before 1.2.0-beta gets its take-profit at the next sync while it is still pending.

`get_strategy_pnl` sums the journal by strategy:

- A buy whose `closes` names a sale forms a sell-first round trip, computed as okx-trading's `tiers.py` does. The coins gained are the quantity received after the coin fee, less the quantity sold. They are valued at the buy-back price, and the quote left over from the sale's net proceeds is added. The trip counts once the buys have received at least the quantity sold, or once none of its closing orders is still open.
- Other Spot fills use the average cost, fees included. Swaps use OKX's closing P&L less fees.
- The result gives the realized USDT, the fees, the coins gained, the round trips and what is still open: inventory at cost, sales awaiting a buy-back, and open orders with the value of open buys. Gains are dated by their closing fill.

OKX does not let a tag be added to an existing order. `okx-mcp journal label -file labels.jsonl` tags past orders in the journal only, never on OKX. The file has one JSON object per line: `{"order_id":"…","tag":"T-ARB-4","closes":"<sale order ID>","note":"…"}`. A later label replaces an earlier one, and empty `tag` and `closes` remove it. A label applies as soon as a sync reads the order. `journal sync` only syncs. `journal show` and `journal pnl` mirror the two tools, and `-offline` reads the journal without a key. With `serve -hide-amounts`, the journal tools and `reconcile_orders` remove quantities, values, fees and results, and keep prices, states and tags. `data stats` counts the journal's orders, fills and labels.

### Budgets by strategy

`serve -budgets FILE` applies the user's budgets to Spot buys. Without the option nothing changes. The file is JSON, keyed by strategy, the tag prefix before its first `-` ([example](examples/budgets/budgets.json)):

```json
{
  "T-": {"allow_new_buys": false, "allow_follow_up_buys": true},
  "G-": {"max_open_usdt": "100"},
  "F-": {"max_open_usdt": "60", "max_new_usdt_per_day": "60"},
  "default": {"max_open_usdt": "50"}
}
```

- **New and follow-up buys.** A buy that names a sale in `closes` is a follow-up buy: only `allow_follow_up_buys` applies to it, because the `closes` rule already bounds it by the sale's proceeds. Every other Spot buy is a new buy: `allow_new_buys`, `max_open_usdt` and `max_new_usdt_per_day` apply. Both flags default to `true`.
- **Open exposure.** `max_open_usdt` bounds what the strategy has in use on USDT pairs, as the journal stores it: the inventory at average cost (as `get_strategy_pnl` reports it), the unfilled part of open new buys and the pending new stop-buys, plus the buy being placed.
- **Daily new buys.** `max_new_usdt_per_day` bounds the new buys placed in the last 24 hours: open ones at their full size, the others at what filled.
- **Default.** `default` covers untagged buys and the strategies without a budget of their own; `untagged` can have its own. Without `default`, those buys have no budget.
- **Where.** `place_order`, `place_trigger_order`, each buy of `place_batch_orders` (checked together) and an `amend_order` that adds to a Spot buy (by what it adds, as a new buy even on a buy-back, since enlarging it needs a plan). Sales, reductions, cancellations and swaps are not affected, and the reduce-only and closing exemptions of the per-order limit are unchanged.

The file is read before every Spot buy, so an edit applies at once. `serve` refuses to start with an invalid file, and a file that becomes unreadable refuses Spot buys until it is fixed. A check and its buy hold a lock, so two buys never use the same room. A refusal sends nothing, starts with `strategy budget` and is logged in `risk/refusals.jsonl` with the reason `strategy budget`. `get_strategy_pnl` lists each budget with its strategies and its use. The journal is read as stored: fills since the last sync count as the open orders they came from, and an order placed outside this server counts once a sync has read it.

### Reconcile open orders

`reconcile_orders` and `okx-mcp reconcile` compare the orders expected open with the open orders on OKX, regular and algo. By default the expected orders are the journal's open orders as stored, without a sync first. The CLI's `-file` (a JSON array, or one object per line) and the tool's `expected` list replace them, for instance with the orders a strategy's own state file holds. Each entry gives `order_id` or `client_order_id` and `instrument`. It may add `kind` (`order` or `algo`), `side`, `price`, `trigger_price`, `take_profit_trigger` and `stop_loss_trigger` (algo orders), `size`, `filled`, `state` and `tag`: only the fields given are compared.

The report lists:

- **missing**: expected orders that OKX no longer lists as open. The final state comes from OKX (`filled`, `canceled`), with the filled quantity and average price. For an algo order, the state is `triggered` when an order names it, and `not_pending` otherwise.
- **unexpected**: open orders the expected side lacks, with the journal's state and tag when it knows them.
- **differences**: side, price, trigger, size, filled quantity or state. A trailing stop's trigger follows the market and is not compared.
- **opened_by_expected**: orders created by an expected order, such as a TP/SL attached to it or an order placed when its trigger fired. They do not count as differences.
- **unjournaled_fills**: OKX fills of the last 7 days (`fills_since`) that the journal has not recorded, and whether it knows their order.

`in_sync` is true when nothing differs and every listing was complete. The CLI exits with an error otherwise, which suits a scheduled check. All requests are signed GETs, and no request is new: the comparison changes neither the account nor the journal. With `fix_journal` (`-fix-journal`), the journal is then synced from OKX and the result reports what the sync read. The file or list is never changed.

### Value and money in

`get_equity_report` and `okx-mcp value` follow the account's value against the money put in, as okx-trading's `track.py` does:

- **value**: Trading, Funding and Simple Earn Flexible at last Spot prices, as `get_portfolio`;
- **money in**: the baseline at its own prices, plus deposits less withdrawals, each at its USDT value on arrival;
- **hold**: the benchmark. It is the baseline holdings and every deposit kept as it came, so a coin deposit stays that coin, valued at the period's prices;
- **result** = value − money in = **market** (hold − money in, what holding would have made) + **trading** (value − hold).

Each row closes a UTC day or month on its last snapshot, and gives the changes since the previous row. Unless `offline`, a call takes a snapshot (at most one every 5 minutes) and reads the deposit and withdrawal histories since the baseline. Those are two signed GETs, `asset/deposit-history` and `asset/withdrawal-history`. Only the currency, amount, time and state are kept, under a hash of OKX's record ID. A coin deposit is valued at the close of its one-minute candle. A withdrawal counts its network fee. Snapshots, flows and the baseline live in the [local data store](#local-data-store) and are never pruned.

Detected flows do not count on their own:

- `okx-mcp value flows` compares them with the declared flows, matching the same currency, a quantity within 1% and a time within 3 days.
- P2P, card and fiat purchases never appear in these histories and must be declared.
- Once the comparison is right, `okx-mcp value flows -accept` lets detected flows count from now on, or from `-from DATE`. The option is accepted on the command line only.

`okx-mcp value import -file FILE` reads a baseline, `deposits`, `withdrawals` and `snapshots` in the shape of okx-trading's `state.json`, and ignores other keys. It needs the stored API key, Read is enough, even though it reads a file: it asks OKX for the account configuration only, to file the rows under the key's account. Only `value report -offline` works without a key. A deposit gives `time`, `amount` (its USDT value on arrival) and, for a coin, `asset` and `qty`. An imported baseline replaces the previous one. Without one, the first snapshot is the baseline. `value report` mirrors the tool, `value record` only collects, and `data stats` counts the history. With `serve -hide-amounts`, the report keeps only percentages.

### Watch list and events

`okx-mcp watch` keeps a local list of pairs to watch, each with built-in detectors or [detector plugins](#detector-plugins), and records what they find as events in the [local data store](#local-data-store). It needs no key: a pass reads public candles (the store first, then OKX for the missing closed ones), one Spot tickers request, the journal's open orders and the local news database. It never places, changes or cancels an order. An agent reads the list with `watch_list` and the events with `get_watch_events`. It can change the list only on a server started with `-enable-watch-write`.

```sh
okx-mcp watch add SOL-USDT -detectors price-cross:65.16:up,big-move,rsi -ttl 7d -note "stop F SOL-12" -held
okx-mcp watch add '*' -detectors order-touch   # every Spot USDT pair with an open order in the journal
okx-mcp watch                                  # the list (watch list)
okx-mcp watch once                             # one pass; exit code 3 when an action event appeared
okx-mcp watch events -severity action -since 2026-12-21
okx-mcp watch wait -timeout 1h                 # block until a new action event; exit code 3
okx-mcp watch pause SOL-USDT                   # resume, remove
okx-mcp watch add-from-scan -file scan.json -top 5 -ttl 7d
okx-mcp watch ack 12,13 -note "order still open"   # events -unacked shows the others
okx-mcp watch changes                          # who changed the list, and when
```

| Detector | Event | Default severity |
|---|---|---|
| `price-cross:PRICE:up\|down` | The 5-minute high or low since the last pass crossed the price | action |
| `big-move[:PCT_1H:PCT_4H]` | A change of at least 3 % in 1 h or 4 % in 4 h for BTC and ETH, 5 % and 8 % for others | action when down or held, else info |
| `rsi[:LOW:DROP:HIGH:RISE]` | `oversold-dip`: RSI(14) of 1-hour candles ≤ 25 and 24 h change ≤ −8 %; `overbought-spike`: ≥ 78 and ≥ +10 % | dip action; spike info, action when held |
| `volume-spike[:RATIO:PCT]` | The last hour's volume at least 4× the 24 h hourly average, with a 1 h move of at least 2 % | info |
| `daily-close-level:PRICE:below\|above:1d\|1d_okx` | The last daily close is past the level (`1d` closes at 00:00 UTC, `1d_okx` at 16:00 UTC) | action |
| `regime:DAYS:1d\|1d_okx` | The daily close moved to the other side of its simple average over DAYS (2 to 200) | action |
| `news-risk` | Security, delisting or network outage news on the asset in the last 24 h, from the local news database | action |
| `order-touch` | An open journal order's price, trigger or TP/SL leg was within the range since the last pass: it may have filled | action |
| `range-swing:STEP:MIN[:HOURS]` | At least MIN round trips a day of STEP % on hourly closes over HOURS (6 to 96, default 48) | info |

`@info` or `@action` after a detector sets its severity, as in `big-move@info`. `price-cross` and `regime` note the price or the regime at the first pass and report from the next one. The measures and thresholds repeat okx-trading's `watch.py`: replayed on 19 December 2026 with 19 pairs, both report the same 51 alerts. One difference: a daily close is labelled by its closing time (`2026-12-21 16:00 UTC`), where `watch.py` names the candle's opening day.

- **Deduplication.** An event has a key; the same key is recorded again only after its cooldown: 4 hours for moves, dips, volume and touched orders, 24 hours for spikes and ranges, 36 hours for daily closes and regimes, 7 days for a news item. Events are kept 90 days, and their IDs are never reused, so `after` works as a cursor.
- **Entries.** At most 200, each with up to 10 detectors and a note of 200 characters. The ID is the pair, or `orders` for `*`; `-id` adds a second entry on the same pair, and `-replace` changes one. `-held` marks a held pair. `-ttl` (such as `7d` or `12h`, at most a year) removes the entry when it expires. `-source` is `user` or `agent`.
- **Passes.** `watch once` runs one pass now. `watch serve -interval 5m` runs them until interrupted, and `daemon run` also runs one every `-watch-interval` (5 minutes by default, 0 to disable) when the list is not empty: one daemon per store, as for the [collector](#collector-daemon). Each pass covers the 5-minute range since the previous successful pass of the pair (15 minutes the first time). A pair OKX cannot complete is reported in `last_error` and tried again at the next pass. With 60 pairs, the first pass, which fills the store, took 58 s, and the next ones 19 s.
- **Changes by an agent.** `serve -enable-watch-write` adds four tools: `watch_add`, `watch_remove`, `watch_pause` and `ack_watch_event`. They change the local list only, never the account. An entry added this way has the source `agent` and always expires, after 7 days unless `ttl` says otherwise. Every change to the list is logged with its origin: `cli` for this terminal, `mcp` for an agent, `scanner`, or `expiry`. `watch changes` lists them. `-tags` (or `tags`) links an entry to up to five order tags, such as `F-SOL-12`.
- **A blind watch says so.** No event can mean that nothing happened, or that nobody was looking.
  - When a pair gets no market data for 10 minutes over at least two passes, the watch records one `watch-blind` action event for the pairs concerned, then `watch-restored` (info) once the data is back, with the length of the gap.
  - When no pass runs at all, because the daemon stopped or hangs, nothing can record an event. `watch_list` (`runner.blind`, `runner.warning`) and `get_watch_events` (`warning`) then say so, `watch list` and `watch events` warn on stderr, and `watch wait` ends with exit code 4 after `-blind-after` (15 minutes by default, 0 to never). A pass is late after 15 minutes, or two and a half times the usual gap between passes.
- **Acknowledgment.** `watch ack` or `ack_watch_event` marks events as handled with a note; an event keeps its first acknowledgment. `watch events -unacked` and `unacked` show the rest.
- **Range scanner.** `add-from-scan` reads a [range-scanner](#range-scanner) output and watches its best passing pairs as `scanner` entries with `range-swing` at the smallest step, `big-move` and `news-risk`. A user or agent entry on the same pair is kept as it is. A scanner entry the scan rejects twice in a row is removed.

`watch_list` also says whether a daemon holds the store and how its last watch pass went. Without one, events appear only when the user runs a pass.

### Detector plugins

A watch entry can also run an approved plugin that declares the `watch-detector` capability in its manifest. Name it `plugin:ID` among the detectors, with `@info` or `@action` as for the others, at most three an entry. `-params` (or `plugin_params` in `watch_add`) gives each one its parameters: a JSON object by plugin ID, each up to 4 KiB, checked against the plugin's input schema when the entry is added. The plugin must already be approved, as for `plugins run`.

```sh
okx-mcp plugins enable tier-ladder-detector
okx-mcp watch add OP-USDT -id op-ladder -detectors plugin:tier-ladder-detector,big-move \
  -params '{"tier-ladder-detector":{"step_pct":2,"tiers":4}}'
okx-mcp watch once
```

- **Input.** At each pass of the entry, the core runs the plugin once per pair, with the approval, digest and time limit of any plugin (10 s at most), and at most 50 plugin runs a pass. The plugin receives `{"watch":{...}}`: the entry, the pair, its parameters, the state it returned last time (`null` at first), the last price, the time of the previous pass, and the last 199 closed 5-minute and 250 closed hourly candles followed by the period in progress (99 of each for a pair without that history). A plugin that also declares the capability `watch-indicators` gets the [indicators](#stored-indicators) of both timeframes, for the last closed candle and for the one in progress. A detector plugin declares no `data_requests` and needs no network or key.
- **Output.** It returns `{"events":[...],"state":{...}}`. Each event has a `kind` (lowercase letters, digits and dashes), a `severity`, a message of up to 300 characters, a `key` for deduplication, optional data up to 4 KiB and a cooldown of up to 7 days (4 hours by default). A pass takes at most 10 events. When one breaks a rule, the core rejects the whole result and the entry's `last_error` says why. Events carry the detector `plugin:ID`, and are recorded, deduplicated and acknowledged like the others.
- **State.** An object of up to 16 KiB, kept in the store for the next pass of that entry and pair, even when the entry is replaced or only its severity changes. A `null` state keeps the previous one; a state unused for 8 days is dropped.
- **Where it runs.** `watch once`, `watch serve` and `daemon run` find the plugins with `-plugins-dir` and their approvals with `-config-dir`, as `plugins` does. Without a plugin directory, these detectors fail on their entry only.

In Go, `plugin.MainDetector` reads the pass and decodes the parameters into your own type, and `plugintest.RunDetector` tests it. The [tier-ladder-detector](plugins/tier-ladder-detector/README.md) example follows a virtual tier ladder as `tier_grid.py` trades it, and reports `tier-sell`, `tier-buyback` and `tier-stop` (action), and `ref-trail` (info). Replayed an hour at a time over 1,200 synthetic candles with three settings, it reports the same round trips, rally stops and waiting tiers as [`backtest_ladder`](#ladder-backtest).

[sr-swing-detector](plugins/sr-swing-detector/README.md) follows okx-trading's strategy F: a swing between support and resistance on the side of the 7-day trend. It reports the entry to place, when it must move, and when the entry, the take profit or the stop is touched, with the hourly indicators as context. Its levels match those of `watch.py` on 250 passes drawn from the real candles of five pairs.

<a id="core-and-trading-buckets"></a>
## Portfolio buckets and local reports

The CLI maintains the split. MCP only reads it. Each supplied list replaces that bucket. Include stablecoins if the trading bucket should track available cash. `-restart` resets trading baselines.

```sh
okx-mcp buckets set -core BTC,ETH,SOL -trading SUI,ADA,DOT,USDT -weekly-target 100
okx-mcp buckets show
```

The initial baseline uses Trading, Funding and Simple Earn Flexible holdings. Realized P&L uses average cost and fees, grouped by sale and week starting Monday at 00:00 UTC. The report covers up to twelve weeks of Spot trades against USDT or USDC, subject to the history limits. Check `incomplete` and `untracked_quantity`.

Use a private file for a longer local history. The first two commands below need a Read-only key. The last reads the file.

```sh
okx-mcp archive -file spot.json -market SPOT -since 2026-01-01
okx-mcp archive -file spot.json -market SPOT
okx-mcp archive -file spot.json -show
```

For a report based entirely on example files, run these commands from a fresh working directory containing [examples](examples/).

```sh
okx-mcp equity -file demo-capital.json -input examples/equity.json
okx-mcp alerts -state demo-alerts.json -rules examples/alerts.json -replay examples/prices.json
okx-mcp dashboard -input examples/account.json -equity demo-capital.json -alerts demo-alerts.json -out account.html
```

`snapshot` writes timestamped files. On Unix, the export directory needs mode `0700` and files use `0600`. Keep files and reports private.

## Mobile access

`mobile` is a separate server for private or loopback networks. It exposes only `get_asset_price`, `get_instrument`, `get_open_interest` and `get_funding_rate`. It loads no OKX credentials or plugins. It offers no account, skill or order tools.

```text
okx-mcp mobile -listen PRIVATE_IP:PORT -cert CHAIN.pem -key KEY.pem -token-file TOKEN
```

Use a trusted certificate for the specified IP and a private token file with mode `0600` containing 32 random bytes encoded as 64 hex characters. The client must support TLS 1.3, stateless MCP Streamable HTTP POST to `/mcp` and Bearer authorization. The server rejects wildcard listeners, URL parameters and browser Origin headers. Keep it on a private network.

## Local plugins

Run `scripts/build-all-plugins.sh` from the repository root to build all plugins under `build/all-plugins/`. The [scripts guide](scripts/README.md#build-all-plugins) covers paths, verification and ZIP packaging.

To [install the built plugins](scripts/README.md#install-the-built-plugins), preview the destination with `scripts/install-all-plugins.sh --dry-run`, then run `scripts/install-all-plugins.sh`. Plugins stay disabled. The script uses the checkout’s CLI and leaves the installed binary untouched.

The executable and its plugin packages are distributed separately. The core scans direct subdirectories of the configured plugin directory. It never installs or approves packages during discovery. Use `go run ./cmd/okx-mcp plugins list` to inspect the checkout’s CLI without replacing an installed binary.

```sh
okx-mcp plugins list
okx-mcp plugins scan -json
okx-mcp plugins list -plugins-dir "$HOME/.local/share/okx-mcp/plugins"
okx-mcp config paths -json
```

`-plugins-dir` takes precedence over `OKX_PLUGINS_DIR` and the user default. This path is independent of `-config-dir`. On macOS and Windows, the default is `okx-mcp/plugins` under the user configuration directory. A missing directory yields an empty catalog.

Example inventory with two fictional packages.

```text
PLUGIN         VERSION  LANGUAGE  COMPATIBILITY  STATUS    REASON
count-samples  1.2.0    Go        Compatible     Disabled
weekly-report  0.4.1    Rust      Incompatible   Disabled  core version outside supported range
```

### Approval and execution

Only the CLI can grant or revoke trust. Verify the source and executable before approving a package. A SHA-256 digest checks the file against its manifest. It does not authenticate the publisher.

| Command after `okx-mcp plugins` | Behavior |
|---|---|
| `list`, `scan` | Rescan without executing. Add `-json` for machine-readable output. |
| `info ID`, `help ID` | Show the description, version constraints, example and schemas |
| `doctor`, `validate ID` | Inspect the entire directory or one package without running it |
| `install [ID] -from DIR [-dry-run]` | Install one plugin or the batch from an absolute parent directory without overwriting or approving packages. Use `-dry-run` to preview. Repeated runs install only missing packages and report differences. |
| `enable ID` | Record approval for the verified installation without executing it |
| `test ID` | Run the approved example and check the response schema |
| `run ID -input FILE` | Read an input object from a file or `-` for stdin |
| `disable ID` | Revoke approval even after removing the package |

`config paths -json` reports `plugins_dir` and `plugins_file`. Use the same settings for the CLI and server. Approval is tied to the installed path and manifest, including the executable digest. Changes require a new review and approval. Installation, execution and approval updates share a lock for each policy file. A stale `plugins.json.lock` should only be removed after verifying no operation is active.

The server caches the catalog at startup. After installation or approval, call `refresh_plugins`, check `list_plugins` and inspect `get_plugin_schema`. Before every launch, the manager rechecks the package and approval, then runs a verified temporary copy. Revocation blocks execution even with an old catalog. Treat documentation and results as untrusted data.

The child receives JSON and a minimal environment without OKX credentials. Linux uses `/usr/bin/prlimit` to bound virtual address space and CPU time, which follows the plugin's deadline. The protocol limits also apply on Windows and macOS. The process retains your user privileges. Only approve trusted local code.

### Plugin manifest

Each package supplies a UTF-8 `manifest.json` of up to 64 KiB. This Linux x86-64 example uses a placeholder SHA-256 value. The build script computes the real digest.

```json
{
  "id": "count-samples",
  "name": "Count Samples",
  "description": "Count the supplied samples.",
  "version": "1.2.0",
  "language": "Go",
  "protocol": "1.0",
  "core_min": "1.0.0-beta",
  "core_max_exclusive": "2.0.0",
  "platform": "linux/amd64",
  "executable": "plugin",
  "sha256": "0000000000000000000000000000000000000000000000000000000000000000",
  "permissions": [],
  "input_schema": {"type":"object","properties":{"samples":{"type":"array"}},"required":["samples"]},
  "output_schema": {"type":"object","properties":{"count":{"type":"integer"}},"required":["count"]},
  "example": {"samples":[1,2,3]}
}
```

IDs start with a lowercase ASCII letter and use up to 63 lowercase letters, digits or hyphens. `language` is declared by the author. Compatibility checks use the inclusive lower and exclusive upper SemVer bounds, exact protocol and `GOOS/GOARCH`. The executable must be a regular file in the same directory, at most 128 MiB and executable on Unix. Symlinks, duplicate IDs or a changed binary can prevent use. All fields shown above are required. `permissions` must be empty. Optional fields include `author`, `category`, `capabilities`, `timeout_ms` and [`data_requests`](#market-data-for-plugins). `capabilities` lists up to 8 distinct names in the ID format; `watch-detector` makes a [detector plugin](#detector-plugins), which declares no `data_requests`; with it, `watch-indicators` asks for the indicators of each pass.

Schemas must be self-contained, without external lookups or references. Compatible packages start disabled. Review `COMPATIBILITY` and `STATUS` separately. A plugin can describe itself as compatible while awaiting local approval.

### Executable protocol

The core starts one process per approved request. It writes one UTF-8 JSON object followed by a newline and closes stdin.

```json
{"protocol":"1.0","id":"count-samples","data":{"samples":[1,2,3]}}
```

Write exactly one JSON object to stdout.

```json
{"protocol":"1.0","id":"count-samples","result":{"count":3}}
```

The core checks the ID, protocol and both schemas. A domain error returns `error` with string fields `code` and `message` instead of `result`. The core masks plugin diagnostics. With `code` `invalid_field`, optional `field` (a path such as `theses[12].status_history[0].at`) and `rule` (a snake_case token) are shown after a pattern check. Schema failures name the location and keyword, such as `theses[].at (type)`, without the rejected value. Duplicate keys, extra documents, invalid results, nonzero exits, timeouts and cancellations fail the call. Limits are 256 KiB per entire request, 1 MiB per response and 10 seconds per execution, or 60 seconds for a plugin fed with [market data](#market-data-for-plugins). A positive `timeout_ms` can lower the deadline.

### Market data for plugins

A plugin can ask the core for public market data instead of receiving it from the caller. It declares `data_requests` in its manifest, and approval covers that declaration with the rest of the manifest. The [count-candles](plugins/count-candles/README.md) example and the [range scanner](#range-scanner) declare this.

```json
"data_requests": {
  "universe": {"default_top": 50, "max": 100, "skip_assets": ["USDC", "DAI"]},
  "candles": {"timeframes": ["1h", "1d"], "default_days": 60, "max_days": 90},
  "tickers": true,
  "news": {"days": 14},
  "unlocks": {"days": 30}
}
```

- `universe` bounds the instruments. `max` is at most 100.
- `candles` takes timeframes from `5m`, `1h`, `4h`, `1d` and `1d_okx`, up to 365 days. All series together stay under 600,000 candles at the maximum.
- `tickers` adds each pair's last price, best bid and ask with their sizes, and 24-hour volume.
- `news` adds the stored headlines that mention each base asset, read-only from the [news database](#news-analysis). The window is the days before `as_of`, at most 90.
- `unlocks` adds the scheduled token unlocks of the following days, at most 180.

The caller chooses with reserved input fields, which the plugin's input schema declares:

- `instruments`: Spot USDT pairs;
- `top`: the most traded live USDT pairs by 24-hour volume, skipping `skip_assets`. It defaults to `default_top` without `instruments`;
- `days`: the candle window;
- `as_of`: the decision time. Candle windows end at the last close at or before it, as in `get_candles`. Tickers, instrument states and the ranking stay current;
- `offline`: read the local data store only. Explicit instruments are then required.

How the core collects:

- Before the plugin starts, the core reads candles from the [local data store](#local-data-store), asks OKX only for the missing confirmed ones, and stores them.
- It writes everything to `market.json`, which is read-only and at most 64 MiB, in the plugin's private temporary directory. The request names the file in `"market":"market.json"`.
- The collection runs outside the plugin lock and its deadline. Such a plugin may set `timeout_ms` up to 60 seconds, and the Linux CPU limit follows the deadline.

What the plugin receives:

- Unknown pairs are listed in `unavailable`. Missing candles are counted, never interpolated.
- `news_checked` and `unlocks_checked` tell an empty list from a source that was not read.
- No key, balance or order is ever supplied. `permissions` stays empty, and the plugin needs no network.
- The [Go SDK](sdk/go/) reads the file with `plugin.MainMarket`, and `plugintest.RunMarket` tests it.

`okx-mcp plugins run` and `plugins test` collect the same way. They take `-data-dir`, `-news-db` and `-demo`. Collection errors such as an unknown pair are shown as `market data: …`. Plugin errors stay masked.


### Range scanner

[range-scanner](plugins/range-scanner/README.md) uses this data to rank Spot USDT pairs for range trading. By default it scans the 40 most traded pairs, skipping stablecoins and wrapped assets, over 60 days of 1h and 1d candles. For each pair it reports:

- swings and trend;
- two backtests: the grid of okx-trading's `grid_scan.py`, which starts from USDT, and strategy T, which starts from coins and sells first;
- liquidity at the order size, as `scan_spot_liquidity` measures it;
- risk news and token unlocks.

It then returns `passed` or the reasons for rejection. On the same candles, its grid gives the same numbers as `grid_scan.py`.

```sh
echo '{"top":40,"days":60}' | okx-mcp plugins run range-scanner -input -
```

## Analysis catalog

`list_skills` always returns the 13 names with input descriptions, outputs and JSON examples. `configured` is true if the current catalog includes at least one enabled skill. Check `list_plugins` for individual availability. The core alone lists the names with `configured` false.

The following independent Go plugins are version 1.0.0, except backtest-expert, drawdown-circuit-breaker, signal-postmortem, trade-hypothesis-ideator, trade-performance-coach and trader-memory-core at 1.0.1 and pre-trade-discipline-gate at 1.2.0. Their [Python audits](docs/AUDITS_PYTHON.md) and [160 reference cases](internal/mcpserver/testdata/skills/) cover expected results and rejections.

| Plugin | What it does |
|---|---|
| [crypto-regime-analyzer](plugins/crypto-regime-analyzer/README.md) | Combine the available component scores into a market regime, coverage measure and zone. |
| [drawdown-circuit-breaker](plugins/drawdown-circuit-breaker/README.md) | Calculate realized losses, losing streaks and a suggested pause from a supplied trading history. |
| [position-sizer](plugins/position-sizer/README.md) | Estimate a position size and loss at the stop, rounded to the instrument lot. |
| [pre-trade-discipline-gate](plugins/pre-trade-discipline-gate/README.md) | Check a list of proposed trades and return findings for each candidate and an overall decision. |
| [signal-postmortem](plugins/signal-postmortem/README.md) | Measure signal accuracy and five-day returns by source, taking the predicted direction into account. |
| [technical-analyst](plugins/technical-analyst/README.md) | Aggregate daily bars into completed ISO weeks and evaluate weekly price reversals and swing levels. |
| [trade-performance-coach](plugins/trade-performance-coach/README.md) | Compare a recorded trade with its plan and suggest rules for the next session. |
| [trader-memory-core](plugins/trader-memory-core/README.md) | Validate a trading thesis in memory and return its identifier without storing it. |
| [weekly-performance-digest](plugins/weekly-performance-digest/README.md) | Summarize a week of closed trades by currency, holding period and risk multiple. |
| [backtest-expert](plugins/backtest-expert/README.md) | Score a crypto backtest across five dimensions and stress its trading costs. |
| [residual-edge-analyzer](plugins/residual-edge-analyzer/README.md) | Estimate factor exposures, residuals and Newey–West standard errors using least squares. |
| [strategy-pivot-designer](plugins/strategy-pivot-designer/README.md) | Detect plateaus, weak cost resilience and risk signals across consecutive backtests. |
| [trade-hypothesis-ideator](plugins/trade-hypothesis-ideator/README.md) | Extract evidence from a crypto strategy context and rank supplied hypotheses. |

Nine more plugins are called with `run_plugin`, or by the [watch list](#detector-plugins) for the two detectors.

| Plugin | What it does |
|---|---|
| [plan-builder](plugins/plan-builder/README.md) | Build the `plan` of a Spot entry with the server's loss formula, reduced to fit the risk cap. |
| [range-scanner](plugins/range-scanner/README.md) | Rank Spot USDT pairs for range trading on data supplied by the core. |
| [tier-ladder-detector](plugins/tier-ladder-detector/README.md) | Watch detector: follow a virtual tier ladder and report the levels touched. |
| [sr-swing-detector](plugins/sr-swing-detector/README.md) | Watch detector: follow a swing between support and resistance on the side of the trend. |
| [news-impact-analyzer](plugins/news-impact-analyzer/README.md) | Classify a dated headline and the price reaction before it. |
| [news-event-backtester](plugins/news-event-backtester/README.md) | Replay one event at the next minute close, with costs. |
| [news-market-strategy](plugins/news-market-strategy/README.md) | Compare holding with selling at a hypothetical price. |
| [count-samples](plugins/count-samples/README.md), [count-candles](plugins/count-candles/README.md) | Examples of the protocol, without and with market data from the core. |

For example, after installing and inspecting the weekly digest package, approve it locally and run its example.

```sh
okx-mcp plugins validate weekly-performance-digest
okx-mcp plugins enable weekly-performance-digest
okx-mcp plugins test weekly-performance-digest
```

After refreshing the server catalog, call `run_skill` with this argument object.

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

The response contains `name` and `result`. In this example `result.summary.total_realized_pnl` is 5. For `run_plugin` replace `name` with `id` in both request and response. Both interfaces use the same local approval and execution checks. Missing or failed plugins return an error.

### Upgrading an older client

Remove `-skills-dir` and its value from the server arguments. The server rejects that option. Install and approve the desired plugins locally, restart the server and check `list_plugins`. The 13 `run_skill` names and JSON requests are unchanged. Each call requires its matching enabled plugin. Standalone collection, file-based journals and other workflows outside the catalog are archived in [the last main revision with those scripts](https://github.com/atam84/okx-mcp/tree/c8b5d7e4ac2ed1dbd2142aadef7ffd8e93575186).

## Create a Go plugin

### Choose where the data comes from

| Your plugin needs | Declare in the manifest | SDK entry point | Start from | Run it with |
|---|---|---|---|---|
| Only what the caller sends | nothing | `plugin.Main` | [count-samples](plugins/count-samples/README.md) | `run_plugin`, `plugins run` |
| Public candles, tickers, news or unlocks | [`data_requests`](#market-data-for-plugins) | `plugin.MainMarket` | [count-candles](plugins/count-candles/README.md) | `run_plugin`, `plugins run` |
| To follow a pair over time and raise events | `"capabilities": ["watch-detector"]`, plus `"watch-indicators"` for the indicators | `plugin.MainDetector` | [tier-ladder-detector](plugins/tier-ladder-detector/README.md) | the [watch](#detector-plugins) |

**A plugin never opens the SQLite files.** The core reads them and passes on what the manifest declares, so approving the manifest tells the user exactly what the plugin sees. The process gets neither the path nor the environment to find them. It runs with the user's rights, so nothing technical stops it from looking: a plugin that does breaks that promise, may read the private order journal, and fails when the schema changes. Instead:

- Past candles: `data_requests.candles`. The core reads the store first and completes it from OKX.
- Indicators: `watch-indicators` in a detector. Elsewhere, compute them from the candles supplied.
- Memory between two runs: a detector returns a `state` of up to 16 KiB, which the core keeps. Other plugins are stateless; the caller passes what they need.
- Account data, such as orders or fills: the caller passes it in `data`, from an MCP tool or an export.
- Something else in the store: write a script that [reads SQLite](#reading-sqlite-directly), or add the source to `data_requests` in the [core](internal/marketdata/supply.go).

### Create the module

From the repository root, copy the [working counter](plugins/count-samples/README.md) to a new module. The example uses Go 1.26, Bash, sed and sha256sum. If `plugins/count-records` already exists, stop and choose another ID.

```sh
(
  set -eu
  dst=plugins/count-records
  mkdir "$dst"
  for file in go.mod main.go main_test.go manifest.template.json VERSION README.md README.fr.md SKILL.md LICENSE
  do
    sed -e 's/count-samples/count-records/g' -e 's/Count Samples/Count Records/g' \
      "plugins/count-samples/$file" > "$dst/$file"
  done
)
```

The copy counts top-level elements. When changing the calculation, keep these files in sync.

| File | What to change |
|---|---|
| `go.mod` and `VERSION` | Keep the [local SDK](sdk/go/README.md) replacement. Version the plugin independently of the core. |
| `main.go` | Define typed request and result objects. Validate domain rules and pass the exact ID and handler to `plugin.Main`. Reserve stdout for the protocol. |
| `main_test.go` | Cover a normal request, empty input, invalid data and boundaries. Exercise the protocol with `plugintest.Check`. |
| `manifest.template.json` | Match the ID, schemas and example to the code. Keep the build placeholders for version, platform, executable and SHA-256. |
| `README.md`, `README.fr.md` and `SKILL.md` | Explain units, limits, expected results and workflow. |
| `LICENSE` | Include the terms for your code. Put any applicable upstream notices in `THIRD_PARTY_NOTICES.md`. The scripts copy these files into the package. |

Review the files before running this test. It builds a temporary core and approves only your local copy in a temporary configuration. Linux requires `/usr/bin/prlimit`.

```sh
(
  set -eu
  tmp=$(mktemp -d)
  trap 'rm -r -- "$tmp"' EXIT
  export OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
  (cd plugins/count-records && go test -race ./... && go vet ./...)
  go build -o "$tmp/okx-mcp" ./cmd/okx-mcp
  scripts/build-plugin.sh count-records "$OKX_PLUGINS_DIR"
  "$tmp/okx-mcp" plugins list
  "$tmp/okx-mcp" plugins validate count-records
  "$tmp/okx-mcp" plugins enable count-records
  "$tmp/okx-mcp" plugins test count-records
  printf '%s\n' '{"samples":[1,null,[2,3]]}' | "$tmp/okx-mcp" plugins run count-records -input -
  "$tmp/okx-mcp" plugins disable count-records
)
```

Both requests return `{"count":3}`. Only the new source directory remains. To keep the plugin, build it into the plugin directory shown by `config paths`, validate and approve that installation, then call `refresh_plugins` or restart the server. New IDs appear in `list_plugins` without rebuilding the core.

### Create a detector

Copy a detector the same way, then replace its rules in `main.go`.

```sh
(
  set -eu
  dst=plugins/my-detector
  mkdir "$dst"
  for file in go.mod main.go main_test.go manifest.template.json VERSION README.md README.fr.md SKILL.md LICENSE
  do
    sed -e 's/tier-ladder-detector/my-detector/g' -e 's/Tier Ladder Detector/My Detector/g' \
      "plugins/tier-ladder-detector/$file" > "$dst/$file"
  done
)
```

This detector reports each 5-minute close above a price. It shows the three parts: typed parameters, the candles not read yet, and the state.

```go
package main

import (
	"encoding/json"
	"fmt"

	"github.com/atam84/okx-mcp/sdk/go"
)

type params struct {
	Above float64 `json:"above"`
}

type state struct {
	LastMS int64 `json:"last_ms"`
}

func detect(w plugin.Watch, p params) (plugin.DetectorOutput, error) {
	var out plugin.DetectorOutput
	if p.Above <= 0 {
		return out, plugin.Invalid("must_be_positive", "watch.params.above")
	}
	s := state{LastMS: w.SinceMS} // first pass: nothing before the previous one
	_ = json.Unmarshal(w.State, &s)
	for _, b := range w.M5[:len(w.M5)-1] { // the last candle is in progress
		if b.OpenMS <= s.LastMS {
			continue
		}
		s.LastMS = b.OpenMS
		if b.Close > p.Above {
			out.Events = append(out.Events, plugin.DetectorEvent{Kind: "close-above", Severity: plugin.Action,
				Message: fmt.Sprintf("%s closed at %g, above %g", w.Instrument, b.Close, p.Above), Key: fmt.Sprintf("close:%d", b.OpenMS)})
		}
	}
	if len(out.Events) > 10 { // the core refuses more
		out.Events = out.Events[len(out.Events)-10:]
	}
	raw, err := json.Marshal(s)
	msg := json.RawMessage(raw)
	out.State = &msg
	return out, err
}

func main() { plugin.MainDetector("my-detector", detect) }
```

Describe the parameters under `watch.params` in the input schema: the core checks them when the entry is added. Adapt the output schema, the `example` and the tests, build and approve the package as above, then add it to the watch:

```sh
okx-mcp watch add SOL-USDT -id my-test -detectors plugin:my-detector -params '{"my-detector":{"above":60}}'
okx-mcp watch once
```

## Create a skill

A skill describes a workflow. A plugin supplies executable code. An agent can use a skill to combine several existing tools without writing Go.

### Write an agent guide

Write `SKILL.md` in English so the same guide works across locales. Place it beside the plugin source before building. Use a regular UTF-8 file of at most 64 KiB. Read the packaged guide through MCP with `get_plugin_help`. The CLI command `plugins help ID` shows the manifest description, example and schemas. To give the workflow to a client directly, use its own skill directory, for example `.claude/skills/count-records/SKILL.md` for a project.

```markdown
---
name: count-records
description: Count the top-level items of a supplied JSON array.
---

1. Ask for the sample array. Never request credentials.
2. Find count-records in list_plugins and check get_plugin_schema.
3. If missing or disabled, report the status and stop.
4. Pass the supplied array to run_plugin. For the sample input, use
   {"id":"count-records","data":{"samples":[1,null,[2,3]]}}.
5. Report the actual count. The sample returns 3. A nested array counts once.
```

The guide cannot grant permissions. For a real request, replace the sample array with the user's data.

### Extend the built-in skill catalog

Adding a directory or a guide leaves `list_skills` unchanged. Prefer `run_plugin` for new analyses. If existing clients also need a new `run_skill` name, add its name, inputs, output and example to [skills.json](internal/mcpserver/skills.json). Supply a matching plugin. Add [reference cases](internal/mcpserver/testdata/skills/) for the example, a boundary and a rejection. Update the catalog counts, tests, help and [MCPB manifest](packaging/mcpb/manifest.template.json), then rebuild the core and test both MCP tools.

## Market data examples

The JSON examples below are MCP tool arguments. Prices and quantities often use decimal strings. One basis point (bp) equals 0.01%.

### Open interest, funding and leverage

Use `get_open_interest` for a current snapshot and historical changes. Choose a supported contract, period and window.

```json
{"instrument":"BTC-USDT-SWAP","period":"1h","limit":24}
```

`get_funding_rate` returns a forecast and recent settlements for a perpetual swap. Check the settlement interval before comparing rates.

```json
{"instrument":"BTC-USDT-SWAP","limit":3}
```

The private `get_fee_rates` tool reads the account's fee level for a Spot pair such as `BTC-USDT` or a linear perpetual such as `BTC-USDT-SWAP`. Rates are costs in basis points: positive for a commission, negative for a rebate. `applicable_scope` names the rate that applies to the instrument: its fee group when OKX lists one for it, otherwise the rate for its quote or margin currency. `round_trip_taker_bps` doubles that taker cost as a starting `cost_bps` for a plan; add the expected spread and slippage. Results are cached for 24 hours.

For the private `get_leverage` tool, choose the relevant position side. The response distinguishes actual leverage, the exchange maximum, local ceiling and demo or live environment.

```json
{"instrument":"BTC-USDT-SWAP","position_side":"net"}
```

### Order book and slippage

`get_order_book` takes a snapshot and can apply a finite number of public WebSocket updates.

```json
{
  "instrument": "BTC-USDT",
  "depth": 20,
  "updates": 10
}
```

Record a public stream, then replay it without network access.

```bash
./okx-mcp books -instrument BTC-USDT -depth 5 -updates 10 -record btc-books.jsonl
./okx-mcp books -instrument BTC-USDT -depth 5 -replay btc-books.jsonl
```

The server checks continuity and rebuilds the book after a resynchronization. Spread statistics restart at each new snapshot. `offline` reads the most recent verified MCP capture. CLI recordings use their own explicit paths. Check timestamps before interpreting a replay.

```json
{"instrument": "BTC-USDT", "depth": 5, "offline": true}
```

For `analyze_order_book` specify an amount in USDT or a base quantity. Inspect the weighted price, visible depth, unfilled size and spread statistics. They describe the observed book. Latency, competing orders and later cancellations can change a fill.

```json
{
  "instrument": "BTC-USDT",
  "size_usdt": "500",
  "band_bps": "5",
  "updates": 10
}
```

### Closed candles and indicators

Use `get_candles` with a UTC cutoff to fetch complete 1-minute, 5-minute, hourly, 4-hour or daily windows. Two daily timeframes are never mixed: `1d` covers UTC days from 00:00 (OKX `1Dutc`), and `1d_okx` is the OKX default daily candle, which closes at 16:00 UTC (midnight in Hong Kong). Each daily series states its `daily_close_utc`, and the two are stored as separate series. `get_spot_indicators` and `get_spot_levels` accept the same timeframes. Each interval ends at its most recent closed bar at or before the cutoff. Candles are read from the [local data store](#local-data-store) first; OKX is asked only for missing slots, and `fetched_candles` counts them (0 means no request). An offline request uses the store only. Missing coverage or gaps can prevent analysis.

```json
{
  "instrument": "BTC-USDT",
  "timeframes": ["1m", "5m", "1h"],
  "limit": 20,
  "as_of": "2026-12-18T23:27:19Z",
  "offline": false
}
```

`analyze_spot_regime` uses the supplied cutoff for both the asset and BTC context. This analysis is distinct from the `crypto-regime-analyzer` plugin, which scores user-supplied components.

```json
{"instrument":"ETH-USDT","as_of":"2026-12-18T23:00:00Z"}
```

`get_spot_indicators` and `get_spot_levels` share the instrument, timeframe and observation count (`limit`: 250 candles by default for the indicators, 120 for the levels). Indicators summarize closed bars. Level analysis reports repeated lows and highs, distances and touches.

```json
{"instrument":"BTC-USDT","timeframe":"5m","limit":120}
```

### Local data store

okx-mcp keeps public market data in one SQLite file per environment, `live.db` or `demo.db`, in `-data-dir`, `OKX_DATA_DIR` or `~/.local/share/okx-mcp/data`. The directory is created with mode 0700 and the files with 0600. No key is stored. The same file holds the [order journal](#order-journal-and-results-by-strategy) and the [value history](#value-and-money-in): these are private account data, filed under an account fingerprint, never pruned and never sent anywhere. It also holds the [watch list and its events](#watch-list-and-events).

- **Read-through.** `get_candles`, `get_spot_indicators`, `get_spot_levels` and `analyze_spot_regime` read the store, fetch only the missing closed candles from OKX and write them back. A second identical request makes no request. Several servers can share the store.
- **Immutable candles.** Only confirmed candles are stored. A candle OKX later reports with other values keeps its stored value; the call fails and the conflict is recorded for review.
- **Earlier cache.** The JSON day files of `~/.cache/okx-mcp/candles` (`OKX_CANDLES_DIR`) are imported once per pair and timeframe, on first use. They are only read; invalid files are skipped and listed.
- **Schema.** The file carries its schema version. Before an upgrade, okx-mcp copies the file to `live.db.schema-N.bak`; an older binary refuses a newer schema. To roll back, stop every okx-mcp process and put the copy back in place.

`okx-mcp config paths` shows the store of the selected environment. The `data` command maintains it without a key; add `-demo` for the demo store.

```sh
okx-mcp data stats                       # series, candle counts, holes, conflicts, size
okx-mcp data import                      # import the earlier JSON cache now (idempotent)
okx-mcp data backfill -instrument SOL-USDT,ETH-USDT -timeframe 1h,1d_okx -days 365
okx-mcp data verify                      # integrity, holes, conflicts; exits 1 on a problem
okx-mcp data export -instrument SOL-USDT -timeframe 1h -since 2026-12-01 -format csv -out sol.csv
okx-mcp data prune                       # 1m 30 days, 5m 180 days, 1h two years, tickers 7 days
okx-mcp data vacuum
```

`backfill` asks OKX only for the missing closed candles of the window and never changes a stored one. Slots OKX does not return, such as before a listing, stay missing. `export` never overwrites a file and creates it with mode 0600. `prune` deletes only what `-retention` names; 4-hour and daily candles are kept by default.


#### Reading SQLite directly

For a report or a script of your own, prefer `okx-mcp data export`, `indicators export`, `journal show` or the MCP tools: they keep working when the schema changes. When they are not enough, open the file **read-only**.

```sh
db="$HOME/.local/share/okx-mcp/data/live.db"
sqlite3 -readonly "$db" "PRAGMA user_version"
sqlite3 -readonly -header -column "$db" "
  SELECT datetime(c.open_ms/1000, 'unixepoch') AS open_utc, c.close, round(i.rsi_14, 1) AS rsi, round(i.volume_ratio_20, 2) AS volume
  FROM candles c JOIN indicators i USING (inst, tf, open_ms)
  WHERE c.inst = 'SOL-USDT' AND c.tf = '1h'
  ORDER BY c.open_ms DESC LIMIT 5"
```

```python
import os, sqlite3
path = os.path.expanduser("~/.local/share/okx-mcp/data/live.db")
db = sqlite3.connect(f"file:{path}?mode=ro", uri=True, timeout=10)
if db.execute("PRAGMA user_version").fetchone()[0] != 7:
    raise SystemExit("unexpected schema: check this script against CHANGELOG.md")
rows = db.execute("""SELECT open_ms, CAST(close AS REAL) FROM candles
                     WHERE inst = ? AND tf = ? ORDER BY open_ms DESC LIMIT 200""", ("SOL-USDT", "1h")).fetchall()
db.close()
print(len(rows), rows[0])
```

| Tables | Content | Private |
|---|---|---|
| `candles`, `indicators`, `tickers` | Closed candles, their indicators, price snapshots. Key: `inst`, `tf`, `open_ms` | no |
| `candle_conflicts`, `legacy_imports`, `meta` | Review of the store, daemon lease and status | no |
| `watch_entries`, `watch_events`, `watch_changes`, `watch_fired`, `watch_state` | Watch list, events, log of changes, deduplication, detector states | your list and notes |
| `journal_orders`, `journal_events`, `journal_fills`, `journal_labels` | Order journal | **yes** |
| `equity_snapshots`, `equity_baselines`, `cash_flows` | Account value and money in | **yes** |

- **Never write.** okx-mcp relies on rules the file does not enforce, such as candles that never change or a journal line written before an order. Use the commands to change anything.
- **Units.** Times are UTC milliseconds and name the candle's opening. Prices and quantities are text, to stay exact: use `CAST(... AS REAL)` to compute. Indicators are numbers.
- **Versions.** The tables are not a stable interface: check `PRAGMA user_version` (7 since 1.4.0-beta) and read `CHANGELOG.md` before an upgrade. In `indicators`, `version` names the formulas.
- **Live file.** Reading while the server and the daemon write is safe. Keep queries short, and do not use `immutable=1`. The latest writes sit in `live.db-wal`: to copy the store, use `sqlite3 -readonly "$db" ".backup copy.db"`, not `cp`.
- **Privacy.** The file holds your orders and account value. Do not share it, nor a copy of it.

The news database follows the same rules: `revisions` holds the headlines, which are untrusted text and may have several revisions per `source` and `url` (the latest `available_ms` counts), `prices` the minute closes, and `unlocks` the calendar once one was imported.

#### Stored indicators

The store keeps the indicators of its closed 5m, 1h, 4h, 1d and 1d_okx candles: RSI 14, ATR 14, EMA 20 and 50, SMA 20, 50 and 200, MACD 12-26-9, Bollinger bands and the candle's USDT volume over the mean of the 20 before it. The candles stay the only source: indicators are computed from them and can be computed again at any time.

- **One value per candle.** Each value uses exactly 250 consecutive closed candles, so it depends on nothing else and never changes. A candle without them, such as in the first days of a listing or after a hole, has no value; it gets one once the hole is filled.
- **Daemon.** `daemon run` computes them right after the candles: the whole stored history at its first pass, then the new candles. `-indicators=false` turns this off. On 134,796 candles of 33 series, the first computation took 2.7 s and the candle part of the store went from 12.6 to 31 MB.
- **Reading.** `get_indicator_history` and `okx-mcp indicators show` return one row per candle and the crossings: MACD and its signal, EMA 20 and 50, the close and SMA 200, RSI entering 30 or 70, closes leaving the Bollinger bands. Values the store lacks are computed on the fly from its candles, after OKX's public ones complete them. `current` adds the candle in progress at the last price: these values are provisional, never stored, and leave out ATR and volume.
- **One engine.** `get_spot_indicators`, the watch and the detector plugins use the same formulas. The watch's `rsi` detector keeps the 99 closed hours and the one in progress of `watch.py`: against 250 hours, its RSI differs by 0.17 point at most on the pairs tested.
- **Retention.** Indicators leave the store with their candles.

```sh
okx-mcp indicators show -instrument SOL-USDT -timeframe 1h -limit 24 -current
okx-mcp indicators update                # compute what is missing for every stored series
okx-mcp indicators rebuild -instrument SOL-USDT   # compute everything again
okx-mcp indicators export -instrument SOL-USDT -timeframe 1h -since 2026-12-01 -out sol.csv
```

These indicators mostly restate the price, and several of them agree by construction. They describe the past: test a rule on history before trusting it.

#### Collector daemon

`okx-mcp daemon` keeps the store filled so that tools answer from local data. It loads no key and cannot send an order: it reads public candles, tickers and news only.

```sh
okx-mcp daemon -instruments BTC-USDT,ETH-USDT,SOL-USDT -timeframes 5m,1h,1d_okx
okx-mcp daemon status
```

Each pass, every `-interval` (1 minute by default), completes the last 600 closed periods of each pair and timeframe, computes their [indicators](#stored-indicators), stores one ticker snapshot per pair from a single request and, every `-news-interval` (15 minutes, 0 to disable), syncs public news into the news database. Every `-watch-interval` (5 minutes, 0 to disable) it makes a pass of the [watch list](#watch-list-and-events) and logs the events it records. Retention runs hourly. Requests are spaced by 220 ms. After three requests in a row without any answer from OKX, the rest of the pass is skipped and the next pass tries again. One daemon runs per store: it holds a lease renewed at each pass, so a second daemon refuses to start, and a daemon that stopped is replaced once its lease expires (three intervals, at least two minutes). `daemon status` and `data stats` show the lease and the last run of each collector with its errors. `-once` runs a single pass for a scheduler and exits with an error if a collector failed. Servers keep working without the daemon. Holdings, orders and fills are not collected yet.
### Movers and liquidity

For `get_spot_movers`, filter the 24-hour ranking by minimum USDT volume.

```json
{"limit":5,"min_volume_24h_usdt":"100000"}
```

Use `scan_spot_liquidity` to compare volume, bid/ask spread and available size. A passing quote is a snapshot and cannot guarantee execution.

```json
{
  "pairs": ["BTC-USDT", "ETH-USDT", "SOL-USDT"],
  "size_usdt": "500",
  "min_volume_24h_usdt": "50000000",
  "max_spread_bps": "2"
}
```

The CLI can sample the same pairs repeatedly. Here it requests ten observations at 30-second intervals.

```bash
./okx-mcp scan -pairs BTC-USDT,ETH-USDT,SOL-USDT -interval 30s -count 10
```

## Spot simulations

The simulation tools operate independently of the trading tools. They require no OKX key and never submit orders, even in RW mode. Use decimal strings for prices and amounts where the schema requires them.

### Profitability and balances

`calculate_spot_profitability` compares buying then selling against selling units already held and buying them back. Inspect fees on both legs, break-even prices and the separate probability assumptions. The binary model sets `illustrative` when its probability, gain or loss uses a default: treat it as an example, not an estimate for that market. The second cycle measures the change in asset units.

```json
{"buy_price":"99","sell_price":"100"}
```

For `simulate_spot_portfolio`, separate protected units from available inventory. Reference the original cycle when closing it. This example sells five available SOL, records an unrelated cash deposit and buys back 5.04 SOL with the cycle proceeds.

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

Review available, protected and reserved balances separately. The deposit changes portfolio value independently of the cycle result. `closed_cycles` reports each outcome in the starting currency.

### Paper orders and risk controls

`simulate_spot_orders` processes fictional order events in memory. The CLI’s `paper` command persists a journal so the next process can replay fills, reservations, fees, latency, partial executions, cancellations and expiry. Use fresh journal paths for these examples.

```bash
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp paper -journal state/sample-sol -input examples/paper/entry.json
./okx-mcp paper -journal state/sample-sol -input examples/paper/exit.json
./okx-mcp paper -journal state/sample-sol
```

The following fixture exercises a simulated emergency stop and replay.

```bash
./okx-mcp paper -journal state/sample-risk -input examples/paper/risk.json
./okx-mcp paper -journal state/sample-risk
```

The paper broker can limit cycle size, modeled loss, simultaneous cycles, daily loss and drawdown. Correlated markets can share a group. Loss streaks trigger a pause in simulated time. A risk refusal leaves the replay running. Invalid input or inconsistent accounting can stop it. These are simulation controls. The account-level [order controls](#order-controls) are separate.

### DCA, grid and rule-based simulation

Select one rule per input file. Each launch starts a fresh simulated wallet. The DCA example divides 50 USDT into two allocations of up to 25 USDT. The grid tracks a cycle per interval. The strategy example also records a local JSON Lines journal.

```sh
okx-mcp automate -input examples/automation/dca.json
```

```sh
okx-mcp automate -input examples/automation/grid.json
```

```sh
okx-mcp automate -input examples/automation/strategy.json -journal trial.jsonl
```

To observe public quotes, omit the recorded `quotes` and use `-watch 1m -count 60`. This changes the data source while keeping execution simulated.

### Backtesting and reports

Replay bullish and bearish examples in chronological order. Inspect execution costs, unfilled orders, exposure and the benchmark with identical cash flows. The downward scenario sells available inventory before buying it back.

```bash
go build -trimpath -o okx-mcp ./cmd/okx-mcp
./okx-mcp backtest -input examples/backtest/up.json
```

```bash
./okx-mcp backtest -input examples/backtest/down.json
```

The [Go example generator](examples/backtest/main.go) produces 128 synthetic days for the predictive evaluation. Training, calibration and testing use separate periods. The report compares Brier scores for execution and success conditional on closure with historical baselines. Unknown outcomes are excluded from the corresponding calculation.

```bash
go run ./examples/backtest model | ./okx-mcp backtest -input -
```

Write an interactive local report using a synthetic example.

```bash
mkdir -p build
go run ./examples/backtest dashboard | ./okx-mcp backtest -input - -dashboard build/simulation-demo.html
```

### Ladder backtest

`okx-mcp backtest ladder` and the `backtest_ladder` tool test okx-trading's strategy T on one Spot USDT pair. A core share of the coins is never traded. The rest is split into equal tiers on a trailing grid: a tier holding coins sells one step above the reference and rests its buy-back one step under the sale. When nothing is sold and the price falls one step, the reference follows it down.

```bash
okx-mcp backtest ladder -instrument OP-USDT -steps 1.5,2,3
okx-mcp backtest ladder -instrument OP-USDT -start-from usdt -buyback same_quantity -stop-pct 8 -json
```

- **Start.** `-start-from coins` (default) sells first. `usdt` buys first, one step apart under the start price. `mixed` starts `-coin-pct` of the tiers as coins.
- **Buy-back.** `all` (default) spends the tier's whole USDT, so the coins grow after a fall. `same_quantity` buys the sold quantity back and keeps the gain in USDT.
- **Rally stop.** `-stop-pct N` buys a sold tier back at market once the price is N % above its sale.
- **Defaults.** 50 % core, 4 tiers, 100 USDT, maker 8 bps and taker 10 bps, 180 days of 5-minute candles.
- **Report.** Each step runs over the whole window and over each half on its own. The report compares it with holding the coin and gives round trips per day, the average gain per trip and the change in coins.

The candles come from the local store. The missing ones are fetched from OKX's public market data, without a key, and stored: the first 180-day run of a pair takes about a minute and a half. The tool fetches at most about 18,000 candles per call; call it again, or run `okx-mcp data backfill`, for a longer history. `-offline` reads only the store.

Fills are simplified. Inside a candle the price goes open, low, high, close when the candle closes up, else open, high, low, close. A resting order fills at its own price, with the maker fee. Tick size, lot size, minimum order size and book depth are ignored. A tier never sells more coins than it holds. On okx-trading's study candles of 18 December 2026 (8 pairs, 288 runs) the engine gives the results of its `tier_grid.py` script exactly.

### Standalone Go simulation

The [Go simulator](examples/scalping/main.go) runs independently of the MCP server. It uses recorded quotes and hypothetical inputs for a liquidity filter, two round trips and expected value calculations. Its CLI retains the original French option names. Use `--json examples/scalping/tickers.json` to replay a saved OKX response. Only `--actualiser` requests public Spot quotes. Neither source falls back to embedded samples on failure. Select up to 100 distinct USDT pairs and enter plain decimals with up to 20 digits on each side of the separator.

```bash
go run ./examples/scalping
go run ./examples/scalping --taille 100
go run ./examples/scalping --taille 2000
go run ./examples/scalping --achat 101 --vente 100
go run ./examples/scalping --proba 70
go run ./examples/scalping --help
```

## Additional order behavior

These notes describe the RW tools. Review the [mode](#ro-and-rw-modes) and [limits](#order-controls) before considering any change.

- **Trailing stops** take either `callback_ratio` as a positive fraction below one or `callback_spread` as a positive tick-aligned price difference. Without `activation_price`, tracking starts immediately. A conditional start is above the last price for a sell or below for a buy. The response’s `algo_id` identifies the instruction. Acceptance is distinct from execution.
- **Standalone triggers** require `trigger_price` and `order_price`. The latter is a positive limit or `market`. Spot uses the last price. A market buy specifies `size_unit` as `quote`. Linear swaps also accept `mark` or `index` as the trigger source.
- **Batches** use an `orders` array of 1–20 entries. Local validation applies to all rows before submission. Estimated order amounts subject to the cap are added per instrument without offsetting buys against sells. Interpret `accepted`, `rejected` and `unknown` per `client_order_id`.

## Troubleshooting

| Symptom | What to check |
|---|---|
| The server waits silently | `serve` expects MCP messages over stdio. Use `help` for the CLI. |
| Private reads fail while `status` succeeds | Check `check_key_permissions` and use a Read-only key in RO. |
| Every call times out after a network change | Before 1.4.1-beta a process could keep a dead connection for about 15 minutes. Restart it, then check `get_order` for any order sent meanwhile. |
| `50101` or `50102` | Match the demo/live key and check the system clock. Confirm the outcome of any previous write. |
| `50105`, `50111`, `50119` or `50113` | Check the credential set and signature without sharing the secrets. |
| `50110` or `50120` | Check the IP allowlist, key permissions and server mode. |
| No plugins appear | Compare `config paths` for the server and CLI, run `plugins doctor` and refresh the catalog. |
| `run_skill` is unavailable | Check the exact ID and approval. Call `refresh_plugins` and check the plugin status in `list_plugins`. |
| A changed plugin refuses to run | Inspect the new package, validate it and review its approval before refreshing the catalog. |
| `watch wait` exits with 4, or a `watch-blind` event | The watch no longer sees the market. Check `daemon status`, restart the daemon if needed, and check open orders and stops on OKX for the time of the gap. |
| `watch once` or `watch wait` exits with 3 | An action event was recorded; it is not an error. Read it with `watch events -severity action`. |
| A watch entry shows `last_error` | That pair could not be read or evaluated at the last pass, for example a `regime` without enough daily candles; the other pairs were evaluated. For a detector plugin, check that it is enabled and that the daemon uses the same `-plugins-dir` and `-config-dir`. |
| `data store schema N is newer than this okx-mcp` | A newer binary upgraded the store. Upgrade this one, and restart every okx-mcp process that shares it. |

<a id="development"></a>
## Build and test

Run the core checks at the repository root. The SDK and each plugin are separate Go modules. Root-level `go test ./...` does not traverse nested modules.

```sh
go test -race -count=1 ./...
go vet ./...
go mod verify
```

```sh
(cd sdk/go && go test -race -count=1 ./... && go vet ./...)
```

```sh
(cd plugins/count-samples && go test -race ./... && go vet ./...)
scripts/test-plugin.sh
```

### Validate the modular distribution

With Bash, sed and sha256sum installed, run the [stdio integration test](internal/mcpserver/skills_stdio_test.go). On Linux the runner also needs `/usr/bin/prlimit`. Verify that the test ran rather than being skipped.

```sh
go test -count=1 -v ./internal/mcpserver -run '^(TestSkillDistributionStdio|TestMCPBToolCatalog|TestAuditedThesisSchema)$'
```

It starts the core alone in an empty directory, then builds all plugins, checks discovery and overwrite protection, and approves the 13 catalog plugins in a temporary configuration. It compares all catalog examples through both `run_skill` and `run_plugin` with no Python runtime or checkout needed by the server. It also checks the bundled licenses, help, manifest and schema. For the 13 ports it checks the project license and the separate third-party notice against the files at the repository root.

### Replay reference cases

Run the full [JSON corpus](internal/mcpserver/testdata/skills/) or select one module. Tests build plugins in temporary directories.

```sh
go test -count=1 -v ./internal/mcpserver -run '^TestSkillReference'
go test -count=1 -v ./internal/mcpserver -run '^TestSkillReferenceGo$/^crypto-regime-analyzer$'
```

The [comparator](internal/mcpserver/skills_reference_test.go) checks JSON structure, decisions and rounded amounts exactly. Only selected regression fields and the backtest profit factor allow a numerical tolerance. Generated execution timestamps must be valid UTC values.

### Package a plugin

Choose a new absolute output directory. The [packaging script](scripts/package-plugin.sh) tests the module, cross-compiles six targets, checks each ZIP with `unzip` and verifies its SHA-256 checksum. It leaves the core distribution untouched.

```sh
out=$(mktemp -d)
scripts/package-plugin.sh weekly-performance-digest "$out/weekly-performance-digest"
```

Each archive contains one directory with an executable, manifest, version, English README, French README when provided, `SKILL.md`, the license and any applicable third-party notices. Inspect the package and checksums before extracting the matching archive under `plugins_dir`. Avoid overwriting another installation. Review and approve each plugin locally.

### Build the core and desktop bundles

The [build script](scripts/build.sh) produces six CGO-disabled binaries for Linux, macOS and Windows on amd64 and arm64. It moves an existing `dist/` under `build/previous-*/`. The [MCPB script](scripts/package-mcpb.sh) uses npx to validate manifests and create four Windows and macOS bundles. These commands build locally without publishing.

```sh
scripts/build.sh 1.5.0-beta
scripts/package-mcpb.sh 1.5.0-beta
(cd dist && sha256sum -c SHA256SUMS)
```

<a id="roadmap"></a>
## Project status

See the [development log](SUIVI_DEV.md) for completed work, validations and open decisions. The [French reference](README.fr.md) includes the full parameter tables and detailed numerical examples for the simulation tools.

## Continuous integration

[CI](.github/workflows/ci.yml) skips pushes and pull requests that change only the root and `scripts/` READMEs, `SUIVI_DEV.md` or `CHANGELOG.md`. Guides shipped with plugins still trigger CI. It checks formatting, module integrity, vet, lint and race tests across the core, SDK and all plugins, then cross-compiles six targets. In a clean checkout with the Go toolchain from `go.mod` and golangci-lint v2, run `scripts/ci/check.sh`. The exact Linux amd64 tool versions and checksums are in [tools.lock](scripts/ci/tools.lock).

The [security workflow](.github/workflows/security.yml) checks secrets, Go vulnerabilities and CodeQL findings on pull requests, on main and daily. See the [security policy](SECURITY.md) for reporting and release checks.

From a fresh Linux amd64 checkout, use `scripts/ci/package.sh --snapshot` with Go, Node 24, GoReleaser, Syft, Trivy, jq, zip, unzip and dpkg-deb. Outputs under `build/packages/` include the core, four MCPB bundles, six portable archives containing the core and all plugin directories, a CycloneDX inventory and checksums. The [packaging script](scripts/ci/package.sh) compares every archived core and plugin to the binaries scanned by Trivy and checks the final asset list. It refuses existing build directories and cannot publish.

### Publish a version

For eligible pull requests and manual runs, CI tests installation and rollback using a temporary snapshot. The files disappear with the runner. Merging a pull request does not publish binaries. Only a version tag such as `v1.0.0-beta.1` on a commit reachable from `main` starts the [release workflow](.github/workflows/release.yml). The tag determines the core version. Plugins retain their own versions. Tags with a prerelease suffix create a GitHub prerelease.

If the release already exists, [the publisher](scripts/ci/publish.sh) uploads only missing files. It preserves release notes and stops on a conflicting or unverifiable asset.

The publication job waits for CI, security and packaging. It verifies the checksums, attests the files and attaches them to a GitHub release with generated notes. It has no installation or deployment step. See [CHANGELOG.md](CHANGELOG.md) for migration notes.

## License

The core, Go SDK, example programs and 20 bundled plugin projects use the [MIT license](LICENSE). Each platform build includes `LICENSE` beside the binary. Desktop bundles and plugin ZIPs include a copy as well.

The nine analysis and four research plugins adapt work from [claude-trading-skills](https://github.com/tradermonty/claude-trading-skills). Every `LICENSE` is identical to the root MIT license, credited to Amine Tamdy. [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) preserves TraderMonty’s original attribution and MIT terms for the adapted material, including the guides. The 13 plugin packages include both files. Keep them together when redistributing a port.
