package collector

import (
	model "github.com/atam84/okx-mcp/sdk/go/news"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLimits(t *testing.T) {
	for _, status := range []int{200, 302, 429} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" || r.Header.Get("OK-ACCESS-KEY") != "" {
				t.Error("credentials")
			}
			w.WriteHeader(status)
			if status == 200 {
				_, _ = w.Write([]byte(strings.Repeat("x", 4<<20+1)))
			}
		}))
		_, err := fetch(t.Context(), srv.Client(), feed{srv.URL, func([]byte, int64) ([]model.Article, error) { t.Fatal("decoded"); return nil, nil }})
		srv.Close()
		if err == nil {
			t.Fatal(status)
		}
	}
	if _, err := Sync(t.Context(), "", "http://localhost"); err == nil {
		t.Fatal("arbitrary URL")
	}
}
func TestOKX(t *testing.T) {
	data := []byte(`{"code":"0","data":[{"details":[{"title":" ADA listing","url":"https://www.okx.com/help/ada","pTime":"10","businessPTime":"1"}]}]}`)
	a, e := announcements(data, 20)
	if e != nil || len(a) != 1 || a[0].PublishedMS != 10 || a[0].AvailableMS != 20 {
		t.Fatal(a, e)
	}
	if _, e := announcements(data, 5); e == nil {
		t.Fatal("future publication")
	}
	if _, e := SyncPages(t.Context(), "", "okx", 21); e == nil {
		t.Fatal("page limit")
	}
}
func TestRSSCalendar(t *testing.T) {
	raw := []byte(`<rss><channel><item><title>A &amp; B</title><link>https://example.org/a</link><pubDate>Thu, 17 Dec 2026 20:30:00 GMT</pubDate></item></channel></rss>`)
	a, err := rss("fed")(raw, 1900000000000)
	if err != nil || len(a) != 1 || a[0].Title != "A & B" {
		t.Fatal(a, err)
	}
	if _, err := Calendar(t.Context(), "", []byte(`[{"received_ms":1}]`)); err == nil {
		t.Fatal("spoofed receipt")
	}
}
func TestRejectUnsafeInterval(t *testing.T) {
	if err := Watch(t.Context(), "", "okx", nil, 1, 0, nil); err == nil {
		t.Fatal("busy polling")
	}
}
