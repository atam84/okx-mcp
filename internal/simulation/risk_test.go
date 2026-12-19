package simulation

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func controlled(events ...Action) Batch {
	in := sampleBatch(events...)
	in.Initial = in.Initial[:2]
	in.Risk = &RiskLimits{}
	return in
}

func entry(id, asset, qty string, at int64) Action {
	return Action{ID: id, Kind: "buy", Asset: asset, Quantity: qty, Price: "100", TTLMS: 1000, AtMS: at}
}

func checkReason(t *testing.T, out BrokerReport, order, reason string) {
	t.Helper()
	for _, e := range out.Risk.Log {
		if e.OrderID == order && e.Reason == reason {
			return
		}
	}
	t.Fatalf("missing %s on %s: %+v", reason, order, out.Risk)
}

func TestRiskCapsAndGroups(t *testing.T) {
	in := controlled(entry("large", "SOL", "5.01", 0), entry("exact", "SOL", "5.009", 0),
		entry("same", "ETH", "1", 0), entry("other", "BTC", "1", 0), entry("full", "DOT", "1", 0))
	for _, a := range []string{"ETH", "BTC", "DOT"} {
		in.Initial = append(in.Initial, Allocation{Asset: a, PriceUSDT: "100"})
		m := in.Markets[0]
		m.Asset = a
		in.Markets = append(in.Markets, m)
	}
	in.Markets[0].Group = "alts"
	in.Markets[1].Group = "ALTS"
	r := runBatch(t, in)
	if len(r.Orders) != 2 || r.Risk.ActiveCycles != 2 || r.Risk.SizeCapUSDT != "500" || r.Risk.BudgetUSDT != "5" || r.Portfolio.Balances[1].Reserved != "600" {
		t.Fatalf("cap or slots %+v", r)
	}
	checkReason(t, r, "large", "size_cap")
	checkReason(t, r, "same", "correlated_group")
	checkReason(t, r, "full", "max_cycles")
	in = controlled(entry("stress", "SOL", "5", 0))
	in.Risk.StressBps = 101
	checkReason(t, runBatch(t, in), "stress", "stress_budget")
	in.Risk.StressBps = 100
	if len(runBatch(t, in).Orders) != 1 {
		t.Fatal("exact stress budget rejected")
	}
}

func TestRiskDailyIncludesOpenPositionsAndResetsUTC(t *testing.T) {
	// Buy 5 SOL, then drop the mark by 10. The passive holding also falls,
	// so tactical loss is 50 while the absolute decline is 850.
	in := controlled(entry("buy", "SOL", "5", dayMS-10),
		Action{ID: "ask", Kind: "ask", Asset: "SOL", Price: "100", Quantity: "5", AtMS: dayMS - 9},
		Action{ID: "mark", Kind: "mark", Asset: "SOL", Price: "90", AtMS: dayMS - 8},
		entry("blocked", "SOL", "1", dayMS-7),
		Action{ID: "exit", Kind: "close", OrderID: "buy", Price: "90", TTLMS: 100, AtMS: dayMS - 6},
		Action{ID: "bid", Kind: "bid", Asset: "SOL", Price: "90", Quantity: "5", AtMS: dayMS - 5},
		Action{ID: "resume", Kind: "resume", AtMS: dayMS - 4, Note: "reviewed"},
	)
	in.Risk.DrawdownBps = 2000
	r := runBatch(t, in)
	if r.Risk.DailyTacticalUSDT != "-50" || r.Risk.DrawdownBps != "850" || !slices.Equal(r.Risk.Blocks, []string{"daily_loss"}) ||
		len(r.Portfolio.ClosedCycles) != 1 || r.Risk.ActiveCycles != 0 {
		t.Fatalf("daily stop: %+v", r)
	}
	checkReason(t, r, "blocked", "daily_loss")
	checkReason(t, r, "", "resume_blocked")
	in.Events = append(in.Events, entry("next", "SOL", "1", dayMS))
	r = runBatch(t, in)
	if r.Risk.DailyTacticalUSDT != "0" || r.Risk.DayStartUSDT != "9150" || len(r.Risk.Blocks) != 0 || r.Risk.ActiveCycles != 1 {
		t.Fatalf("day roll: %+v", r)
	}
}

func TestRiskFlowAdjustedDrawdown(t *testing.T) {
	in := controlled(
		Action{ID: "shock", Kind: "mark", Asset: "SOL", Price: "93.75"},
		Action{ID: "add", Kind: "deposit", Asset: "USDT", Quantity: "950"},
		Action{ID: "take", Kind: "withdraw", Asset: "USDT", Quantity: "475"},
		Action{ID: "resume", Kind: "resume", Note: "premature"},
		entry("blocked", "SOL", "1", 0),
	)
	r := runBatch(t, in)
	if r.Risk.DailyTacticalUSDT != "0" || r.Risk.AdjustedPeakUSDT != "10500" || r.Risk.DrawdownBps != "500" ||
		r.Portfolio.DifferenceUSDT != "0" || !slices.Equal(r.Risk.Blocks, []string{"drawdown"}) {
		t.Fatalf("external flow distorted drawdown: %+v", r)
	}
	checkReason(t, r, "blocked", "drawdown")
	in.Events = append(in.Events, Action{ID: "recovery", Kind: "mark", Asset: "SOL", Price: "100"},
		entry("still", "SOL", "1", 0), Action{ID: "ok", Kind: "resume", Note: "reviewed"}, entry("new", "SOL", "1", 0))
	r = runBatch(t, in)
	checkReason(t, r, "still", "drawdown")
	if len(r.Orders) != 1 || r.Orders[0].ID != "new" {
		t.Fatalf("restart: %+v", r)
	}
}

func TestRiskHaltAfterPartialAndExistingExit(t *testing.T) {
	for _, reason := range []string{"halt", "unknown_order", "feed_lost"} {
		in := controlled(entry("buy", "SOL", "4", 0),
			Action{ID: "ask", Kind: "ask", AtMS: 1, Asset: "SOL", Price: "100", Quantity: "2"},
			Action{ID: "stop", Kind: reason, AtMS: 2},
			Action{ID: "late", Kind: "ask", AtMS: 3, Asset: "SOL", Price: "100", Quantity: "2"},
			Action{ID: "exit", Kind: "close", AtMS: 4, OrderID: "buy", Price: "100", TTLMS: 10},
			Action{ID: "again", Kind: "halt", AtMS: 5},
			Action{ID: "bid", Kind: "bid", AtMS: 6, Asset: "SOL", Price: "100", Quantity: "2"},
			entry("refused", "SOL", "1", 7))
		r := runBatch(t, in)
		if len(r.Orders) != 2 || r.Orders[0].Status != "cancelled" || r.Orders[0].Remaining != "2" || r.Orders[1].Status != "filled" ||
			len(r.Fills) != 2 || r.Portfolio.Balances[1].Available != "2000" || r.Risk.ActiveCycles != 0 {
			t.Fatalf("halt failed: %+v", r)
		}
		checkReason(t, r, "buy", reason)
	}
}

func TestRiskReconciliationSurvivesJournalReplay(t *testing.T) {
	dir := t.TempDir()
	in := controlled(entry("pending", "SOL", "1", 0),
		Action{ID: "wrong", Kind: "reconcile", Asset: "USDT", Quantity: "1900"},
		Action{ID: "override", Kind: "resume", Note: "premature"},
		entry("refused", "SOL", "1", 1))
	first, err := Paper(dir, &in)
	if err != nil {
		t.Fatal(err)
	}
	checkReason(t, first, "pending", "balance_mismatch:USDT")
	checkReason(t, first, "refused", "balance_mismatch:USDT")
	if first.Portfolio.Balances[1].Available != "2000" {
		t.Fatal("balance changed by reconciliation")
	}
	if _, err := Paper(dir, &Batch{Risk: &RiskLimits{MaxSizeBps: 600}}); err == nil {
		t.Fatal("changed limits accepted")
	}
	replay, err := Paper(dir, nil)
	if err != nil || !reflect.DeepEqual(first, replay) {
		t.Fatalf("replay %v %+v", err, replay)
	}
	next := Batch{Events: []Action{
		{ID: "ok", Kind: "reconcile", Asset: "USDT", Quantity: "2000", AtMS: 2},
		entry("waiting", "SOL", "1", 3),
		{ID: "review", Kind: "resume", Note: "the journal now matches", AtMS: 4},
		entry("allowed", "SOL", "1", 5),
	}}
	got, err := Paper(dir, &next)
	if err != nil || got.Risk.ActiveCycles != 1 || len(got.Risk.Blocks) > 0 || got.Orders[1].ID != "allowed" {
		t.Fatalf("resume: %+v %v", got, err)
	}
	checkReason(t, got, "waiting", "reconciliation_required")
	in.Events = append(in.Events, next.Events...)
	if !reflect.DeepEqual(runBatch(t, in), got) {
		t.Fatal("journal changed risk decisions")
	}
}

func TestRiskLossStreakAndCooldown(t *testing.T) {
	in := controlled()
	for i := range 3 {
		id := fmt.Sprint(i)
		in.Events = append(in.Events, entry(id, "SOL", "1", 0),
			Action{ID: "ask" + id, Kind: "ask", Asset: "SOL", Price: "100", Quantity: "1"},
			Action{ID: "close" + id, Kind: "close", OrderID: id, Price: "99", TTLMS: 50},
			Action{ID: "bid" + id, Kind: "bid", Asset: "SOL", Price: "99", Quantity: "1"})
	}
	in.Events = append(in.Events, entry("early", "SOL", "1", 1799999))
	r := runBatch(t, in)
	if r.Risk.Assets[0].PausedUntilMS != 1800000 || len(r.Portfolio.ClosedCycles) != 3 {
		t.Fatalf("%+v", r)
	}
	checkReason(t, r, "early", "asset_pause")
	in.Events = append(in.Events, entry("ready", "SOL", "1", 1800000))
	if r = runBatch(t, in); r.Risk.ActiveCycles != 1 || r.Risk.Assets[0].PausedUntilMS != 0 {
		t.Fatalf("cooldown: %+v", r)
	}
}

func TestRiskValidationAndLegacy(t *testing.T) {
	in := controlled()
	in.Risk.MaxCycles = -1
	if _, err := ReplayOrders(in); err == nil {
		t.Fatal("invalid limit accepted")
	}
	in = controlled(Action{ID: "r", Kind: "resume"})
	if _, err := ReplayOrders(in); err == nil || !strings.Contains(err.Error(), "note") {
		t.Fatalf("resume: %v", err)
	}
	in.Risk = nil
	if _, err := ReplayOrders(in); err == nil {
		t.Fatal("legacy ignored control event")
	}
	in.Events = []Action{entry("large", "SOL", "6", 0)}
	r := runBatch(t, in)
	if r.Risk != nil || len(r.Orders) != 1 {
		t.Fatal("old orders changed")
	}
}

func TestRiskReconcileAllPocketsAtFullPrecision(t *testing.T) {
	in := controlled()
	in.Markets[0].TickSize = "0.00000000000000000001"
	in.Markets[0].LotSize = in.Markets[0].TickSize
	in.Events = []Action{
		{ID: "s", Kind: "sell", Asset: "SOL", Price: "100", Quantity: "1.00000000000000000001", TTLMS: 100},
		{ID: "b", Kind: "bid", Asset: "SOL", Price: "100.00000000000000000001", Quantity: "1.00000000000000000001"},
		{ID: "match", Kind: "reconcile", Asset: "USDT", Quantity: "2100.0000000000000000010100000000000000000001"},
		{ID: "match2", Kind: "reconcile", Asset: "SOL", Quantity: "78.99999999999999999999"},
	}
	r := runBatch(t, in)
	if len(r.Risk.Blocks) != 0 || len(r.Risk.Log) != 2 {
		t.Fatalf("precision lost: %+v %+v", r.Portfolio, r.Risk)
	}
}

func TestRiskPartialCannotReleaseCorrelatedSlot(t *testing.T) {
	in := controlled(entry("buy", "SOL", "3", 0),
		Action{ID: "fill", Kind: "ask", Asset: "SOL", Quantity: "1", Price: "100"},
		entry("again", "SOL", "1", 1000),
		Action{ID: "exit", Kind: "close", OrderID: "buy", Price: "100", TTLMS: 1000, AtMS: 1000},
		entry("during", "SOL", "1", 1001),
		Action{ID: "bid", Kind: "bid", Asset: "SOL", Price: "100", Quantity: "1", AtMS: 1002},
		entry("after", "SOL", "1", 1003))
	r := runBatch(t, in)
	checkReason(t, r, "again", "correlated_group")
	checkReason(t, r, "during", "correlated_group")
	if r.Risk.ActiveCycles != 1 || len(r.Orders) != 3 || r.Orders[2].ID != "after" {
		t.Fatalf("%+v", r)
	}
}

func TestRiskResizesAfterFlowAndThirdTokenFees(t *testing.T) {
	in := controlled(entry("large", "SOL", "5", 0), Action{ID: "withdraw", Kind: "withdraw", Asset: "USDT", Quantity: "100"})
	r := runBatch(t, in)
	checkReason(t, r, "large", "size_cap")
	if r.Orders[0].Status != "cancelled" || r.Risk.DrawdownBps != "0" || r.Portfolio.Balances[1].Available != "1900" {
		t.Fatalf("%+v", r)
	}
	in = sampleBatch(entry("buy", "SOL", "1", 0),
		Action{ID: "ask", Kind: "ask", Asset: "SOL", Price: "100", Quantity: "1"},
		Action{ID: "close", Kind: "close", OrderID: "buy", Price: "100", TTLMS: 100},
		Action{ID: "bid", Kind: "bid", Asset: "SOL", Price: "100", Quantity: "1"})
	in.Events[0].FeeBps = "10"
	in.Events[0].FeeAsset = "FEE"
	in.Risk = &RiskLimits{LossStreak: 1}
	r = runBatch(t, in)
	if r.Risk.Assets[0].PausedUntilMS == 0 || r.Risk.DailyTacticalUSDT != "-0.1" {
		t.Fatalf("fee omitted %+v", r.Risk)
	}
}
