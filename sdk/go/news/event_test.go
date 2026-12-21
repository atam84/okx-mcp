package news

import "testing"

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
	if len(got) != 3 || got[0] != "ADA" || got[1] != "SOL" || got[2] != "USDT" {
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
