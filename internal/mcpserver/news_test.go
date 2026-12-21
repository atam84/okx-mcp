package mcpserver

import (
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"okx-mcp/internal/news"
	"os"
	"path/filepath"
	"testing"
)

func TestNewsLocalOnly(t *testing.T) {
	db := filepath.Join(t.TempDir(), "n.db")
	cs := connect(t, newFake(), Options{NewsDB: db})
	if _, msg := call[news.Results](t, cs, "get_latest_news", nil); msg == "" {
		t.Fatal("read missing history")
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	s, err := news.Open(db, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := model.Article{Title: "Cardano upgrade", URL: "https://example.org/ada", Source: "okx", PublishedMS: 10, ReceivedMS: 20, AvailableMS: 21}
	if _, err = s.Save(t.Context(), []model.Article{a}); err != nil {
		t.Fatal(err)
	}
	in := map[string]any{"assets": []string{"ADA"}, "as_of_ms": 21}
	r, msg := call[news.Results](t, cs, "get_portfolio_news", in)
	if msg != "" || len(r.Items) != 1 {
		t.Fatal(msg, r)
	}
	in["as_of_ms"] = 20
	if r, msg = call[news.Results](t, cs, "get_news_history", in); msg != "" || len(r.Items) != 0 {
		t.Fatal(msg, r)
	}
	in["as_of_ms"] = 21
	in["published_since_ms"] = 11
	if r, msg = call[news.Results](t, cs, "get_asset_news", in); msg != "" || len(r.Items) != 0 {
		t.Fatal("publication window", msg, r)
	}
	if _, msg = call[pluginResult](t, cs, "get_news_impact", map[string]any{"data": map[string]any{}}); msg == "" {
		t.Fatal("unapproved plugin")
	}
}
