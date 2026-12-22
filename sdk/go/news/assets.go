package news

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Lowercase project names that are not ordinary English words.
var names = map[string]string{
	"cardano": "ADA", "solana": "SOL", "bitcoin": "BTC", "ethereum": "ETH", "dogecoin": "DOGE", "polkadot": "DOT",
	"avalanche": "AVAX", "chainlink": "LINK", "litecoin": "LTC", "tether": "USDT", "stellar": "XLM", "optimism": "OP",
	"arbitrum": "ARB", "uniswap": "UNI", "filecoin": "FIL", "aave": "AAVE", "tron": "TRX", "toncoin": "TON",
	"aptos": "APT", "hedera": "HBAR", "starknet": "STRK", "hyperliquid": "HYPE", "celestia": "TIA", "injective": "INJ",
	"algorand": "ALGO", "monero": "XMR", "ripple": "XRP", "worldcoin": "WLD", "ethena": "ENA", "zilliqa": "ZIL",
	"zetachain": "ZETA", "conflux": "CFX", "arweave": "AR", "bittensor": "TAO", "tezos": "XTZ", "zcash": "ZEC",
	"decentraland": "MANA", "apecoin": "APE", "chiliz": "CHZ", "pancakeswap": "CAKE", "sushiswap": "SUSHI",
	"eigenlayer": "EIGEN", "layerzero": "ZRO", "dogwifhat": "WIF", "shiba": "SHIB", "pepe": "PEPE",
}

// Uppercase symbols matched as whole words. Symbols that are also common
// acronyms or words (IP, ZK, NOT, ONE, GAS, S) are left out: they match only
// in explicit pair notation or when the caller requests them.
var symbols = map[string]bool{}

func init() {
	for _, s := range strings.Fields(`BTC ETH SOL ADA DOGE XRP BNB DOT AVAX LTC LINK USDT USDC OKB
		OP ARB XLM UNI FIL AAVE ATOM TRX TON SUI APT HBAR STRK HYPE TIA INJ ALGO PEPE SHIB XMR WLD ENA
		JUP PYTH SEI LDO CRV DYDX AXS MANA APE CHZ XTZ ETC BCH POL MATIC ICP RENDER GRT STX FET ORDI
		BONK WIF FLOKI JTO ONDO PENDLE ETHFI EIGEN ZRO TAO ENS SNX YFI 1INCH GMX RUNE KSM EGLD SAND
		GALA THETA IOTA NEO CFX KAS MINA ZIL ZETA PAXG XAUT DAI EURC RLUSD USDG PNUT RVN ZEC MKR IMX
		LRC CELO BLUR SSV SUSHI CAKE COMP LUNA LUNC USTC BERA KAITO NEAR`) {
		symbols[s] = true
	}
}

// Quote currencies of explicit pairs and instrument IDs: FIL/USDC,
// SOL-USDT, BTC-USDT-SWAP, BTC-USD-251226.
var pair = regexp.MustCompile(`\b([A-Z0-9]{1,12})[-/](USDT|USDC|USDG|USD|BTC|ETH|OKB|EUR|DAI)(?:-(?:SWAP|[0-9]{6}))?\b`)

// Assets returns the symbols an article names. Explicit symbols require
// uppercase and whole words, so TOP or OPEN never match OP. In a pair only
// the base is the subject, and an unknown base is accepted there because the
// notation is explicit. The quote counts only if the title names it
// elsewhere. Requested symbols extend the known list for one query, which
// also recognizes glued instrument names such as PNUTUSDT.
func Assets(a Article, requested ...string) []string {
	known := func(s string) bool {
		return symbols[s] || len(s) > 1 && slices.Contains(requested, s)
	}
	seen := map[string]bool{}
	if a.Source == "solana" {
		seen["SOL"] = true
	}
	title := pair.ReplaceAllStringFunc(a.Title, func(m string) string {
		base := pair.FindStringSubmatch(m)[1]
		if strings.IndexFunc(base, unicode.IsLetter) >= 0 {
			seen[base] = true
		}
		return " "
	})
	for _, word := range strings.FieldsFunc(title, func(c rune) bool { return !unicode.IsLetter(c) && !unicode.IsNumber(c) }) {
		if asset, ok := names[strings.ToLower(word)]; ok {
			seen[asset] = true
		}
		if known(word) {
			seen[word] = true
			continue
		}
		for _, quote := range []string{"USDT", "USDC"} {
			if base, ok := strings.CutSuffix(word, quote); ok && known(base) {
				seen[base] = true
			}
		}
	}
	out := []string{}
	for symbol := range seen {
		out = append(out, symbol)
	}
	sort.Strings(out)
	return out
}
