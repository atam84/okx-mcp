package news

import (
	"net/url"
	"slices"
	"sort"
	"strings"
	"unicode"
)

type Event struct {
	Article Article   `json:"article"`
	Reports []Article `json:"reports"`
	Origins int       `json:"origins"`
}

func tokens(title string) []string {
	return strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// Group identical normalized headlines within a rolling day of the first
// publication. Count origins for context, not as proof of independent sourcing.
func Group(items []Article, at int64) []Event {
	sorted := slices.Clone(items)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].PublishedMS < sorted[j].PublishedMS })
	index := map[string]int{}
	events := []Event{}
	for _, a := range sorted {
		if !a.KnownAt(at) {
			continue
		}
		key := strings.Join(tokens(a.Title), " ")
		if key == "" {
			key = a.URL
		}
		i, ok := index[key]
		if !ok || a.PublishedMS-events[i].Reports[0].PublishedMS >= 86400000 || a.EventMS != events[i].Article.EventMS {
			i = len(events)
			index[key] = i
			events = append(events, Event{Article: a})
		}
		e := &events[i]
		if a.AvailableMS < e.Article.AvailableMS {
			e.Article = a
		}
		e.Reports = append(e.Reports, a)
	}
	for i, e := range events {
		hosts := map[string]bool{}
		for _, a := range e.Reports {
			u, _ := url.Parse(a.URL)
			hosts[strings.ToLower(u.Hostname())] = true
		}
		events[i].Origins = len(hosts)
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].Article.AvailableMS > events[j].Article.AvailableMS })
	return events
}
