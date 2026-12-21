package news

import (
	"database/sql"
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"os"
	"path/filepath"
	"testing"
)

func TestRevisions(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "dir ?", "news.db")
	if _, err := Open(path, false); err == nil {
		t.Fatal("read created database")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	s, err := Open(path, true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := model.Article{Title: "first", Source: "okx", URL: "https://www.okx.com/a", PublishedMS: 1, ReceivedMS: 2, AvailableMS: 3}
	b := a
	b.Title = "corrected"
	b.AvailableMS = 4
	if n, e := s.Save(ctx, []model.Article{a, a, b}); e != nil || n != 2 {
		t.Fatal(n, e)
	}
	if _, e := s.Save(ctx, []model.Article{a}); e == nil {
		t.Fatal("older revision")
	}
	ro, err := Open(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	for _, item := range []model.Article{a, b} {
		got, err := ro.Latest(ctx, item.AvailableMS, 2)
		if err != nil || len(got) != 1 || got[0] != item {
			t.Fatal(got, err)
		}
	}
	b.Title = "third"
	if _, err = ro.Save(ctx, []model.Article{b}); err == nil {
		t.Fatal("write through reader")
	}
	if _, err = s.Save(ctx, []model.Article{b, {}}); err == nil {
		t.Fatal("invalid batch")
	}
	if got, e := s.Latest(ctx, 10, 1); e != nil || got[0].Title != "corrected" {
		t.Fatal(got, e)
	}
}
func TestRejectOtherDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-news.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE user_data (data TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(path, true); err == nil {
		t.Fatal("claimed unrelated file")
	}
	var n int
	if err = db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type='table'").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}
