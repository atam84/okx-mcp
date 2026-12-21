#!/usr/bin/env bash
# Replay fictional observations. No news collector, exchange or account is used.
set -euo pipefail
cd "$(dirname "$0")/../.."
tmp=$(mktemp -d)
trap 'rm -r -- "$tmp"' EXIT
unset OKX_CONFIG_FILE
export OKX_CONFIG_DIR="$tmp/config" OKX_PLUGINS_DIR="$tmp/plugins"
cli="$tmp/okx-mcp"
go build -o "$cli" ./cmd/okx-mcp
for id in news-impact-analyzer news-event-backtester news-market-strategy; do
  scripts/build-plugin.sh "$id" "$OKX_PLUGINS_DIR"
  if "$cli" plugins test "$id" 2>/dev/null; then exit 1; fi
  "$cli" plugins enable "$id"
  "$cli" plugins test "$id" | jq -e 'type=="object"'
done

"$cli" news backtest -input examples/news/event-window.json | jq -e '.entry_ms==120000 and .net_bps>279 and .net_bps<280'
impact=examples/news/sol-impact.json
"$cli" news impact -input "$impact" |
  jq -e '.classification.category=="NETWORK_OUTAGE" and .assessment=="REVIEW"'
if jq '.as_of_ms=2999' "$impact" | "$cli" news impact -input - 2>/dev/null; then exit 1; fi
"$cli" news compare -input examples/news/sol-scenarios.json |
  jq -e '.assessment=="NO_AUTOMATIC_ACTION" and .reentry_break_even>99 and .scenarios[1].sold_percent==25'

# A fixed, independently chosen paper plan sells 5 of 20 available SOL.
# Only 2 SOL fill before expiry. The cash and asset fees differ on reentry.
at=$(jq '.article.available_ms' "$impact")
for batch in entry exit; do
  jq --argjson at "$at" '.events[].at_ms += $at' "examples/paper/$batch.json" |
    "$cli" paper -journal "$tmp/paper" -input - > "$tmp/$batch"
done
jq -e --argjson at "$at" '.fills[0].at_ms>$at and .fills[0].quantity=="2"' "$tmp/entry"
jq -e '.portfolio.balances[0] | .protected=="60" and .available=="20" and .reserved=="0" and .gains=="0.00799"' "$tmp/exit"
"$cli" paper -journal "$tmp/paper" | cmp - "$tmp/exit"
echo "Offline event and paper replay passed"
