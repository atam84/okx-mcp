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
