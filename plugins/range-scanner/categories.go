package main

import (
	"slices"

	"github.com/atam84/okx-mcp/sdk/go"
)

// categoryNames are the categories a caller may exclude. Tokenized stocks
// and commodities come from OKX's instrument category; the others from the
// built-in lists below, which are incomplete by nature: extend them with
// extra_assets.
var categoryNames = []string{"memecoins", "tokenized_stocks", "stablecoins", "wrapped", "commodities"}

var builtIn = map[string][]string{
	// The stablecoin and wrapped sets include grid_scan.py's STABLE_OR_WRAPPED.
	"stablecoins": {"USDC", "USDG", "DAI", "FDUSD", "TUSD", "PYUSD", "USDE", "EURC", "EUR", "USDP", "BUSD", "RLUSD", "USD1", "SUSDE", "USDS", "GHO", "FRAX", "LUSD", "CRVUSD", "USDD"},
	"wrapped":     {"WBTC", "STETH", "WSTETH", "WETH", "CBBTC", "WEETH", "RETH", "CBETH", "TBTC", "METH", "JITOSOL", "MSOL", "BNSOL"},
	"commodities": {"XAUT", "PAXG"},
	"memecoins": {"DOGE", "SHIB", "PEPE", "BONK", "WIF", "FLOKI", "TRUMP", "PUMP", "MEME", "BOME", "NEIRO", "PNUT", "MEW", "POPCAT", "TURBO",
		"BRETT", "MOG", "PEOPLE", "FARTCOIN", "SPX", "MELANIA", "GOAT", "MOODENG", "DOGS", "CAT", "BABYDOGE", "SATS", "PENGU"},
}

// category returns the first category that names the base asset, or "".
func category(s settings, row plugin.MarketInstrument) string {
	switch row.Category {
	case "stocks":
		return "tokenized_stocks"
	case "commodities":
		return "commodities"
	}
	for _, c := range []string{"stablecoins", "wrapped", "commodities", "memecoins"} {
		if slices.Contains(builtIn[c], row.Base) || slices.Contains(s.extra[c], row.Base) {
			return c
		}
	}
	return ""
}
