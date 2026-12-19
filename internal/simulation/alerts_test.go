package simulation

import "testing"

func TestBacktestAlerts(t *testing.T) {
	for _, tc := range []struct {
		event  Action
		reason string
	}{
		{Action{ID: "lost", Kind: "feed_lost", AtMS: 110, Note: "gap"}, "feed_lost"},
		{Action{ID: "mismatch", Kind: "reconcile", AtMS: 110, Asset: "SOL", Quantity: "1"}, "balance_mismatch"},
	} {
		in := fixture(t, "up")
		in.Events = []Action{tc.event}
		r := replayStrategy(t, in)
		if len(r.Alerts) != 1 || r.Alerts[0].Severity != "critical" || r.Alerts[0].Reason != tc.reason || r.Alerts[0].EventID != tc.event.ID || r.Alerts[0].AtMS != 110 || r.Broker.Orders[0].Status != "cancelled" {
			t.Fatalf("unexpected incident or duplicate cancellation: %+v", r.Alerts)
		}
	}
	in := fixture(t, "up")
	in.Plans[0].Quantity = "10"
	in.Events = []Action{{ID: "verified", Kind: "reconcile", AtMS: 120, Asset: "SOL", Quantity: "80"}, {ID: "review", Kind: "resume", AtMS: 130, Note: "ok"}}
	r := replayStrategy(t, in)
	if len(r.Alerts) != 1 || r.Alerts[0].Severity != "warning" || r.Alerts[0].Reason != "size_cap" {
		t.Fatalf("unexpected alerts: %+v", r.Alerts)
	}
}
