package history

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"okx-mcp/internal/okx"
)

type fixture struct {
	uid     string
	perm    string
	demo    bool
	pages   [][]okx.Fill
	queries []okx.FillQuery
}

func (f *fixture) AccountConfig(context.Context) (okx.AccountConfig, error) {
	return okx.AccountConfig{UID: f.uid, Perm: f.perm, AcctLv: okx.AcctSpot, IP: "203.0.113.9"}, nil
}
func (f *fixture) Demo() bool { return f.demo }
func (f *fixture) Fills(_ context.Context, q okx.FillQuery) ([]okx.Fill, error) {
	f.queries = append(f.queries, q)
	if len(f.pages) == 0 {
		return nil, errors.New("connection lost")
	}
	page := f.pages[0]
	f.pages = f.pages[1:]
	return page, nil
}

func TestArchive(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "archive.json")
	ctx := context.Background()
	f := &fixture{uid: "1", perm: "read_only"}
	start := now.Add(-120 * 24 * time.Hour)
	stamp := func(d time.Duration) okx.Text { return okx.Text(strconv.FormatInt(now.Add(-d).UnixMilli(), 10)) }
	x := okx.Fill{InstType: "SPOT", InstID: "BTC-USDT", BillID: "12", Ts: stamp(time.Hour)}
	y := x
	y.BillID, y.FillTime = "13", stamp(2*time.Hour)
	f.pages = [][]okx.Fill{{x, y, x}}
	sync := func(at time.Time) (Coverage, error) { return Sync(ctx, f, path, "SPOT", start, at) }
	first, err := sync(now)
	if err != nil || first.Count != 2 || len(first.Gaps) != 1 || first.Gaps[0].Start != start.UnixMilli() {
		t.Fatal(first, err)
	}
	a, err := LoadArchive(path)
	if err != nil || a.Fills[0].BillID != "13" {
		t.Fatal(a, err)
	}
	f.pages = [][]okx.Fill{{x}}
	second, err := sync(now.Add(time.Hour))
	if err != nil || second.Count != 2 || f.queries[1].Begin.UnixMilli() != first.Through-86400000+1 {
		t.Fatal(second, err)
	}
	f.pages = [][]okx.Fill{{}}
	later := now.Add(101 * 24 * time.Hour)
	third, err := sync(later)
	if err != nil || third.Count != 2 || len(third.Gaps) != 2 || third.Gaps[1].Start != second.Through+1 {
		t.Fatal(third, err)
	}
	f.demo = true
	if _, err := sync(later.Add(time.Hour)); err == nil {
		t.Fatal("other environment")
	}
	f.demo = false
	f.uid = "2"
	if _, err := sync(later.Add(time.Hour)); err == nil {
		t.Fatal("other account")
	}
	f.perm = "read_only,trade"
	if _, err := Account(ctx, f); err == nil {
		t.Fatal("trade key")
	}
}

func TestArchivePagesAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "archive.json")
	f := &fixture{uid: "1", perm: "read_only"}
	now := time.Now()
	page := make([]okx.Fill, okx.PageSize)
	for i := range page {
		page[i] = okx.Fill{BillID: strconv.Itoa(i + 1), InstType: "SPOT", InstID: "XYZ-USDT", Ts: okx.Text(strconv.FormatInt(now.Add(-time.Hour).UnixMilli(), 10))}
	}
	sync := func(at time.Time) (Coverage, error) {
		return Sync(context.Background(), f, path, "SPOT", time.Time{}, at)
	}
	f.pages = [][]okx.Fill{page, {page[0]}}
	if info, err := sync(now); err != nil || info.Count != 100 || f.queries[1].After != "100" {
		t.Fatal(info, err)
	}
	before, _ := os.ReadFile(path)
	bad := page[0]
	bad.Fee = "1"
	for _, pages := range [][][]okx.Fill{{page}, {page, page}, {{bad}}} {
		f.pages = pages
		if _, err := sync(now.Add(time.Minute)); err == nil {
			t.Fatal("partial sync accepted")
		}
		after, _ := os.ReadFile(path)
		if !bytes.Equal(before, after) {
			t.Fatal("archive changed")
		}
	}
}
