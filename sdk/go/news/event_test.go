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
