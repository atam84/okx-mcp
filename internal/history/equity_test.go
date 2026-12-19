package history

import (
	"context"
	"okx-mcp/internal/okx"
	"path/filepath"
	"testing"
	"time"
)

func TestEquity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.json")
	data := EquityInput{Samples: []Sample{{3, "102.01"}, {1, "100"}, {2, "101.03"}}, Flows: []Flow{{"d", 2, "deposit", "1.02"}, {"w", 3, "withdraw", "2.01"}}}
	for range 2 {
		line, err := Merge(path, "", data)
		if err != nil {
			t.Fatal(err)
		}
		pts, err := line.Points()
		if err != nil || len(pts) != 3 || pts[1].PnL != "0.01" || pts[2].PnL != "3" || pts[2].NetFlows != "-0.99" {
			t.Fatal(pts, err)
		}
	}
	for _, f := range []Flow{{"d", 2, "deposit", "1.03"}, {"x", 1, "deposit", "10"}, {"x", 4, "withdraw", "10"}, {"x", 2, "deposit", "-1"}, {"x", 2, "buy", "1"}} {
		if _, err := Merge(path, "", EquityInput{Flows: []Flow{f}}); err == nil {
			t.Fatal(f)
		}
	}
	if _, err := Merge(path, "", EquityInput{Samples: []Sample{{2, "0"}}}); err == nil {
		t.Fatal("conflicting timestamp")
	}
	if _, err := LoadTimeline(path); err != nil {
		t.Fatal(err)
	}
}
func (f *fixture) Balance(context.Context) (okx.AccountBalance, error) {
	return okx.AccountBalance{TotalEq: "12.34", UTime: "1700000000000"}, nil
}
func TestRecord(t *testing.T) {
	f := &fixture{uid: "1", perm: "read_only"}
	path := filepath.Join(t.TempDir(), "t.json")
	now := time.UnixMilli(1700000000000)
	record := func() error { _, err := Record(context.Background(), f, path, now); return err }
	if err := record(); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(path, "", EquityInput{Samples: []Sample{{2, "0"}}}); err == nil {
		t.Fatal("mixed offline")
	}
	f.uid = "2"
	if record() == nil {
		t.Fatal("mixed accounts")
	}
	f.uid = "1"
	now = now.Add(time.Hour)
	if record() == nil {
		t.Fatal("stale balance")
	}
}
