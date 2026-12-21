package news

import (
	"sort"
	"strings"
	"unicode"
)

var names = map[string]string{"cardano": "ADA", "solana": "SOL", "bitcoin": "BTC", "ethereum": "ETH", "dogecoin": "DOGE", "polkadot": "DOT", "avalanche": "AVAX", "chainlink": "LINK", "litecoin": "LTC", "tether": "USDT"}

// Explicit symbols require uppercase. Avoid ambiguous substrings and words.
func Assets(a Article) []string {
	seen := map[string]bool{}
	if a.Source == "solana" {
		seen["SOL"] = true
	}
	for _, word := range strings.FieldsFunc(a.Title, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsNumber(c) }) {
		if asset, ok := names[strings.ToLower(word)]; ok {
			seen[asset] = true
		}
		switch word {
		case "BTC", "ETH", "SOL", "ADA", "DOGE", "XRP", "BNB", "DOT", "AVAX", "LTC", "LINK", "USDT", "USDC", "OKB":
			seen[word] = true
		}
	}
	out := []string{}
	for symbol := range seen {
		out = append(out, symbol)
	}
	sort.Strings(out)
	return out
}
