package news

import (
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"okx-mcp/internal/dashboard"
	"okx-mcp/internal/localdata"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPortfolioNews(t *testing.T) {
	var a dashboard.Account
	if err := localdata.Read("../../examples/account.json", &a); err != nil {
		t.Fatal(err)
	}
	assets := AccountAssets(a)
	if !slices.Equal(assets, []string{"BTC", "ETH", "USDT"}) {
		t.Fatal(assets)
	}
	s, e := Open(filepath.Join(t.TempDir(), "n.db"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	article := model.Article{Source: "calendar", URL: "https://example.org/eth", Title: "ETH upgrade", PublishedMS: 1, ReceivedMS: 2, AvailableMS: 3, EventMS: 8}
	if _, e = s.Save(t.Context(), []model.Article{article}); e != nil {
		t.Fatal(e)
	}
	for _, pair := range []struct {
		at   int64
		want int
	}{{2, 0}, {3, 1}, {8, 0}} {
		r, e := s.QueryNews(t.Context(), Query{Assets: assets, AsOf: pair.at, Upcoming: true})
		if e != nil || len(r.Items) != pair.want {
			t.Fatal(r, e)
		}
	}
}
func TestSafeReport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.html")
	r := Results{Items: []Item{{Article: model.Article{Title: "<script>alert(1)</script>", URL: "javascript:alert(2)"}}}}
	if e := WriteReport(path, r); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(path)
	if e != nil || strings.Contains(string(raw), "<script>") || strings.Contains(string(raw), "javascript:") || !strings.Contains(string(raw), "&lt;script&gt;") {
		t.Fatal("unsafe HTML", e)
	}
	if e = WriteReport(path, r); e == nil {
		t.Fatal("overwrite")
	}
}

// One sync makes every imported article available at the same time. The limit
// must still keep the most recently published events (B01).
func TestNewestFirst(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "n.db"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const available = 1_765_000_000_000
	var batch []model.Article
	for i, title := range []string{"SOL outage 2022", "SOL upgrade 2024", "SOL delisting review 2025"} {
		published := []int64{1_650_000_000_000, 1_710_000_000_000, 1_760_000_000_000}[i]
		batch = append(batch, model.Article{Source: "okx", URL: "https://example.org/sol" + string(rune('a'+i)), Title: title, PublishedMS: published, ReceivedMS: available, AvailableMS: available, EventMS: 1_790_000_000_000 - int64(i)*10_000_000_000})
	}
	if _, e = s.Save(t.Context(), batch); e != nil {
		t.Fatal(e)
	}
	r, e := s.QueryNews(t.Context(), Query{Assets: []string{"SOL"}, AsOf: available, Limit: 1})
	if e != nil || len(r.Items) != 1 || r.Items[0].Article.Title != "SOL delisting review 2025" || !r.Truncated {
		t.Fatal(r, e)
	}
	r, e = s.QueryNews(t.Context(), Query{AsOf: available})
	if e != nil || len(r.Items) != 3 || r.Items[2].Article.Title != "SOL outage 2022" {
		t.Fatal(r, e)
	}
	r, e = s.QueryNews(t.Context(), Query{AsOf: available, Upcoming: true, Limit: 1})
	if e != nil || len(r.Items) != 1 || r.Items[0].Article.Title != "SOL delisting review 2025" {
		t.Fatal("nearest scheduled event first", r, e)
	}
}

// since_ms selects by local availability, so a fresh import hides nothing.
// Publication bounds give a real window and allow paging back (B03).
func TestPublicationWindow(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "n.db"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const available = 1_765_000_000_000
	var batch []model.Article
	for i, published := range []int64{1_700_000_000_000, 1_750_000_000_000, 1_760_000_000_000} {
		batch = append(batch, model.Article{Source: "okx", URL: "https://example.org/n" + string(rune('a'+i)), Title: "ETH notice " + string(rune('A'+i)), PublishedMS: published, ReceivedMS: available, AvailableMS: available})
	}
	if _, e = s.Save(t.Context(), batch); e != nil {
		t.Fatal(e)
	}
	titles := func(q Query) []string {
		q.AsOf = available
		r, e := s.QueryNews(t.Context(), q)
		if e != nil {
			t.Fatal(e)
		}
		var out []string
		for _, it := range r.Items {
			out = append(out, it.Article.Title)
		}
		return out
	}
	if got := titles(Query{Since: 1_740_000_000_000}); len(got) != 3 {
		t.Fatal("availability filter", got)
	}
	if got := titles(Query{PublishedSince: 1_740_000_000_000}); !slices.Equal(got, []string{"ETH notice C", "ETH notice B"}) {
		t.Fatal("publication filter", got)
	}
	if got := titles(Query{Limit: 1, PublishedBefore: 1_760_000_000_000}); !slices.Equal(got, []string{"ETH notice B"}) {
		t.Fatal("page back", got)
	}
	for _, q := range []Query{{PublishedSince: -1}, {PublishedBefore: -1}, {PublishedSince: 5, PublishedBefore: 5}} {
		q.AsOf = available
		if _, e := s.QueryNews(t.Context(), q); e == nil {
			t.Fatal("accepted", q)
		}
	}
}

// A portfolio of altcoins must find its delisting notices (B02).
func TestRequestedAssets(t *testing.T) {
	s, e := Open(filepath.Join(t.TempDir(), "n.db"), true)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	const available = 1_765_000_000_000
	var batch []model.Article
	for i, title := range []string{"OKX will delist FIL/USDC spot trading pair", "OKX to delist perpetual futures for FOOUSDT", "Optimism (OP) network upgrade"} {
		batch = append(batch, model.Article{Source: "okx", URL: "https://example.org/r" + string(rune('a'+i)), Title: title, PublishedMS: available - int64(i), ReceivedMS: available, AvailableMS: available})
	}
	if _, e = s.Save(t.Context(), batch); e != nil {
		t.Fatal(e)
	}
	r, e := s.QueryNews(t.Context(), Query{Assets: []string{"fil", " foo", "OP", "USDC"}, AsOf: available})
	if e != nil || len(r.Items) != 3 {
		t.Fatal(r, e)
	}
	if got := r.Items[0].Assets; !slices.Equal(got, []string{"FIL"}) {
		t.Fatal("quote currency is not the subject", got)
	}
	if got := r.Items[1].Assets; !slices.Equal(got, []string{"FOO"}) {
		t.Fatal(got)
	}
}
