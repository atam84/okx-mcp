package news

import "slices"

type Classification struct {
	Category  string   `json:"category"`
	Tone      string   `json:"tone"`
	Evidence  []string `json:"evidence"`
	Uncertain bool     `json:"uncertain"`
}

var categories = []struct {
	kind, tone string
	words      []string
}{
	{"SECURITY", "negative", []string{"hack", "breach", "exploit", "hacked", "stolen"}},
	{"NETWORK_OUTAGE", "negative", []string{"outage", "halt", "downtime", "disruption", "incident"}},
	{"DELISTING", "negative", []string{"delisting", "delist", "delists"}},
	{"LAWSUIT", "negative", []string{"lawsuit", "sued", "sues"}},
	{"REGULATION", "neutral", []string{"regulation", "regulatory", "sec"}},
	{"ETF", "neutral", []string{"etf", "etfs"}},
	{"TOKEN_UNLOCK", "neutral", []string{"unlock", "unlocks"}},
	{"TOKEN_BURN", "neutral", []string{"burn", "burns"}},
	{"MACRO", "neutral", []string{"inflation", "rates", "fed", "fomc"}},
	{"UPGRADE", "neutral", []string{"upgrade", "upgrades", "fork"}},
	{"LISTING", "positive", []string{"listing", "lists", "list"}},
	{"PARTNERSHIP", "positive", []string{"partnership", "collaboration", "partners"}},
	{"ADOPTION", "positive", []string{"adoption", "adopts"}},
}

func Classify(a Article) Classification {
	c := Classification{Category: "OTHER", Tone: "neutral", Evidence: []string{}}
	words := tokens(a.Title)
	for _, r := range categories {
		for _, word := range r.words {
			if !slices.Contains(words, word) {
				continue
			}
			c.Evidence = append(c.Evidence, word)
			if c.Category == "OTHER" {
				c.Category, c.Tone = r.kind, r.tone
			} else if r.tone != c.Tone {
				c.Uncertain = true
			}
			break
		}
	}
	if c.Category == "OTHER" && a.Source == "fed" {
		c.Category = "MACRO"
	}
	if c.Category == "OTHER" && a.Source == "solana" {
		c.Category = "NETWORK_INCIDENT"
	}
	for _, w := range []string{"rumor", "rumour", "reportedly", "unconfirmed", "denies", "no", "not", "false", "resolved", "denied", "cancels", "cancelled", "may", "could", "postponed"} {
		if slices.Contains(words, w) {
			c.Uncertain = true
			c.Evidence = append(c.Evidence, w)
		}
	}
	if c.Uncertain {
		c.Tone = "neutral"
	}
	return c
}
