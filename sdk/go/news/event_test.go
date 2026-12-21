package news

import (
	"slices"
	"testing"
)

func TestGrouping(t *testing.T) {
	a := Article{"okx", "https://www.okx.com/a", "ADA: upgrade!", 0, 1, 2, 3}
	b := a
	b.Title = "ada upgrade"
	b.URL = "https://www.okx.com/b"
	c := b
	c.AvailableMS = 6
	c.URL = "https://example.org/b"
	items := []Article{a, b, c}
	if e := Group(items, 4); len(e) != 1 || len(e[0].Reports) != 2 || e[0].Origins != 1 {
		t.Fatal(e)
	}
	if e := Group(items, 7); e[0].Origins != 2 {
		t.Fatal(e)
	}
}
func TestAssets(t *testing.T) {
	got := Assets(Article{Title: "Cardano (ADA) and SOL-USDT, consolidation, link, soldier"})
	if !slices.Equal(got, []string{"ADA", "SOL"}) {
		t.Fatal(got)
	}
	for title, want := range map[string][]string{
		"OKX will delist FIL/USDC spot trading pair":                {"FIL"},
		"Trade FIL/USDC and earn USDC":                              {"FIL", "USDC"},
		"Optimism (OP) upgrade, ARB, XLM and UNI listed":            {"ARB", "OP", "UNI", "XLM"},
		"Stellar and Arbitrum notices":                              {"ARB", "XLM"},
		"TOP OPEN markets and a STOP rule":                          nil,
		"OKX to list STRN/USDT (Saturn) for spot trading":           {"STRN"},
		"BTC-USDT-SWAP and ETH-USD-251226 funding":                  {"BTC", "ETH"},
		"OKX to delist perpetual futures for PNUTUSDT":              {"PNUT"},
		"OKX P2P Now Supports Zimbabwe Gold (ZWG)!":                 nil,
		"OKX to list USDC trading pairs for Tokenized Stocks xNVDA": {"USDC"},
		"OKX to update IP whitelist rules for ZK proofs":            nil,
	} {
		if got := Assets(Article{Title: title}); !slices.Equal(got, want) && len(got)+len(want) > 0 {
			t.Fatal(title, got)
		}
	}
	requested := Article{Title: "OKX to delist FOOUSDT and NOT perpetual futures, A notice"}
	if got := Assets(requested); len(got) != 0 {
		t.Fatal(got)
	}
	if got := Assets(requested, "FOO", "NOT", "A"); !slices.Equal(got, []string{"FOO", "NOT"}) {
		t.Fatal(got)
	}
	if got := Assets(Article{Source: "solana", Title: "incident"}); len(got) != 1 || got[0] != "SOL" {
		t.Fatal(got)
	}
}
func TestClassify(t *testing.T) {
	for title, tone := range map[string]string{"ADA partnership": "positive", "SOL outage": "negative", "No SOL outage": "neutral", "Unconfirmed listing": "neutral", "SOL listing after hack": "neutral", "notable news": "neutral"} {
		if c := Classify(Article{Title: title}); c.Tone != tone {
			t.Fatal(c)
		}
	}
}
