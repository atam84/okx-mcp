package news

import "testing"

func TestVisibility(t *testing.T) {
	a := Article{"okx", "https://www.okx.com/a", "Scheduled upgrade", 200, 10, 30, 40}
	if a.KnownAt(39) || !a.KnownAt(40) {
		t.Fatal(a)
	}
	a.ReceivedMS = 1
	if a.KnownAt(1000) {
		t.Fatal("invalid chronology")
	}
	a.ReceivedMS = 30
	a.URL = "file:///secret"
	if a.Validate() == nil {
		t.Fatal("unsafe URL")
	}
}
