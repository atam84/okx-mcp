package simulation

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestRestartAfterPartialFill(t *testing.T) {
	dir := t.TempDir()
	start := sampleBatch(
		Action{ID: "entry", Kind: "sell", Asset: "SOL", Quantity: "5", Price: "100", TTLMS: 10, FeeBps: "10"},
		Action{ID: "p", Kind: "bid", Asset: "SOL", Quantity: "2", Price: "100", AtMS: 2},
	)
	first, err := Paper(dir, &start)
	if err != nil || first.Portfolio.Balances[1].Reserved != "199.8" {
		t.Fatalf("%+v %v", first, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".paper-tmp-interrupted"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	next := Batch{Events: []Action{
		start.Events[1],
		{ID: "timeout", Kind: "tick", AtMS: 10},
		{ID: "repurchase", Kind: "close", AtMS: 11, OrderID: "entry", Price: "99", TTLMS: 100, FeeBps: "10"},
		{ID: "q", Kind: "ask", AtMS: 12, Asset: "SOL", Quantity: "4", Price: "99"},
		{ID: "add", Kind: "deposit", AtMS: 13, Asset: "SOL", Quantity: "1"},
	}}
	want := runBatch(t, sampleBatch(append(start.Events, next.Events...)...))
	for _, input := range []*Batch{&next, nil, &start, &next, nil} {
		got, err := Paper(dir, input)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%+v %v", got, err)
		}
	}
	bad := Batch{Events: []Action{{ID: "extra", Kind: "deposit", AtMS: 20, Asset: "SOL", Quantity: "3"}, {ID: "p", Kind: "tick", AtMS: 21}}}
	if _, err := Paper(dir, &bad); err == nil {
		t.Fatal("conflicting duplicate accepted")
	}
	bad.Events = bad.Events[:1]
	bad.Events = append(bad.Events, Action{Kind: "tick", ID: "earlier", AtMS: 19})
	if _, err := Paper(dir, &bad); err == nil {
		t.Fatal("time reversal accepted")
	}
	start.Initial[0].Available = "2000"
	if _, err := Paper(dir, &start); err == nil {
		t.Fatal("changed initial allocation accepted")
	}
	got, err := Paper(dir, nil)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("failed batch modified state: %+v %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dir, recordName(3))); !os.IsNotExist(err) {
		t.Fatalf("unexpected record: %v", err)
	}
}

func TestJournalDamagedOrIncomplete(t *testing.T) {
	for _, raw := range []string{"{", "null", `{"events":[],"typo":1}`, "{}{}"} {
		if _, err := DecodeBatch(strings.NewReader(raw)); err == nil {
			t.Fatalf("invalid batch accepted %s", raw)
		}
	}
	for _, problem := range []string{"gap", "truncated", "unknown"} {
		t.Run(problem, func(t *testing.T) {
			dir := t.TempDir()
			init := sampleBatch()
			if _, err := Paper(dir, &init); err != nil {
				t.Fatal(err)
			}
			file := recordName(2)
			if problem == "gap" {
				file = recordName(3)
			}
			if problem == "unknown" {
				file = "other"
			}
			if err := os.WriteFile(filepath.Join(dir, file), []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Paper(dir, &init); err == nil {
				t.Fatal("corrupt journal accepted")
			}
		})
	}
}

func TestJournalConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	init := sampleBatch()
	if _, err := Paper(dir, &init); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for _, id := range []string{"a", "b", "c", "d"} {
		wg.Go(func() {
			batch := Batch{Events: []Action{{Kind: "deposit", ID: id, AtMS: 1, Asset: "SOL", Quantity: "1"}}}
			for range 8 {
				_, err := Paper(dir, &batch)
				if err == nil {
					return
				}
				if !strings.Contains(err.Error(), "concurrent") {
					t.Error(err)
					return
				}
			}
			t.Error("retry limit reached")
		})
	}
	wg.Wait()
	r, err := Paper(dir, nil)
	if err != nil || r.EventCount != 4 || r.Portfolio.Balances[0].Available != "24" {
		t.Fatalf("lost updates %+v %v", r, err)
	}
}
