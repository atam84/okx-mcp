package simulation

import (
	"fmt"
	"reflect"
	"testing"
)

func modelInput(t *testing.T) Backtest {
	in := fixture(t, "up")
	in.Plans = nil
	in.Events = nil
	in.Model = &ModelSplit{CalibrationMS: 16 * dayMS, TestMS: 32 * dayMS}
	for i := range 48 {
		at := int64(i) * dayMS
		id := fmt.Sprint(i)
		in.Plans = append(in.Plans, Plan{ID: id, AtMS: at, Asset: "SOL", Regime: "uptrend", Price: "100", Quantity: fmt.Sprint(1 + i%3), LatencyMS: 10})
		price := "101"
		if i%2 == 1 {
			price = "99"
		}
		delay := int64(20)
		if i%4 == 0 {
			delay = 5
		}
		in.Events = append(in.Events,
			Action{ID: "start" + id, AtMS: at, Kind: "mark", Asset: "SOL", Price: "100"},
			Action{ID: "ask" + id, AtMS: at + delay, Kind: "ask", Asset: "SOL", Price: "100", Quantity: "4"},
			Action{ID: "mark" + id, AtMS: at + 100, Kind: "mark", Asset: "SOL", Price: price},
			Action{ID: "bid" + id, AtMS: at + 120, Kind: "bid", Asset: "SOL", Price: price, Quantity: "4"},
			Action{ID: "end" + id, AtMS: at + 4000, Kind: "tick"})
	}
	return in
}

func TestModelNoTestLeakage(t *testing.T) {
	in := modelInput(t)
	first := replayStrategy(t, in)
	m := first.Model
	if m.Execution.Train != 16 || m.Execution.Calibration != 16 || m.Execution.Test != 16 ||
		m.Success.Train != 12 || m.Success.Test != 12 || len(m.Predictions) != 16 || len(m.Results) != 1 {
		t.Fatalf("%+v", m)
	}
	for _, metric := range []Evaluation{m.Execution, m.Success} {
		n := 0
		for _, b := range metric.Bins {
			n += b.Count
			if b.Probability < 0 || b.Probability > 1 || b.Lower > b.Observed+1e-12 || b.Upper < b.Observed-1e-12 {
				t.Fatalf("invalid reliability %+v", b)
			}
		}
		if n != metric.Test || metric.Brier > 1 || metric.Brier < 0 {
			t.Fatal("invalid metrics")
		}
	}
	for i := range in.Events {
		e := &in.Events[i]
		if e.AtMS >= in.Model.TestMS && e.Price == "99" {
			e.Price = "101"
		}
	}
	changed := replayStrategy(t, in)
	if !reflect.DeepEqual(m.Predictions, changed.Model.Predictions) || m.ReferenceUSDT == changed.Model.ReferenceUSDT {
		t.Fatal("test outcomes leaked into predictions")
	}
	in.Model = nil
	plain := replayStrategy(t, in)
	if !reflect.DeepEqual(plain.Broker, changed.Broker) {
		t.Fatal("model modified the reference portfolio")
	}
}

func TestModelPurgesOverlapAndRejectsMissingLabels(t *testing.T) {
	in := modelInput(t)
	in.Model.CalibrationMS += 100
	in.Model.TestMS += 100
	if m := replayStrategy(t, in).Model; m.Excluded != 2 {
		t.Fatalf("purge failed: %+v", m)
	}
	in.Model.TestMS = 1
	if _, err := RunBacktest(in); err == nil {
		t.Fatal("invalid split accepted")
	}
	in.Model.TestMS = 32 * dayMS
	for i := range in.Plans {
		in.Plans[i].LatencyMS = 0
	}
	if _, err := RunBacktest(in); err == nil {
		t.Fatal("single-class training accepted")
	}
}
