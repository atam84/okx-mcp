package simulation

import (
	"fmt"
	"math"
	"math/big"
)

// The model is evaluated on an isolated replay. It never changes the
// reference broker, its risk limits, or a user's paper journal.
type ModelSplit struct {
	CalibrationMS int64 `json:"calibration_ms"`
	TestMS        int64 `json:"test_ms"`
}

type Prediction struct {
	ID        string  `json:"id"`
	Regime    string  `json:"regime"`
	Execution float64 `json:"execution"`
	Success   float64 `json:"success_if_closed"`
	Selected  bool    `json:"selected"`
}

type Reliability struct {
	Count       int     `json:"count"`
	Probability float64 `json:"probability"`
	Observed    float64 `json:"observed"`
	Lower       float64 `json:"lower_95"`
	Upper       float64 `json:"upper_95"`
}

type Evaluation struct {
	Train       int           `json:"train"`
	Calibration int           `json:"calibration"`
	Test        int           `json:"test"`
	Brier       float64       `json:"brier"`
	RegimeBrier float64       `json:"regime_brier"`
	Bins        []Reliability `json:"bins"`
}

type RegimeResult struct {
	Regime        string `json:"regime"`
	Opportunities int    `json:"opportunities"`
	Selected      int    `json:"selected"`
	ReferenceUSDT string `json:"reference_closed_usdt"`
	FilteredUSDT  string `json:"filtered_closed_usdt"`
}

type ModelReport struct {
	Split         ModelSplit     `json:"split"`
	Execution     Evaluation     `json:"execution"`
	Success       Evaluation     `json:"success_if_closed"`
	Excluded      int            `json:"excluded_at_boundaries"`
	Predictions   []Prediction   `json:"predictions"`
	Results       []RegimeResult `json:"results_by_regime"`
	ReferenceUSDT string         `json:"reference_test_excess_usdt"`
	FilteredUSDT  string         `json:"filtered_test_excess_usdt"`
}

type observation struct {
	id, regime        string
	x                 []float64
	phase             int
	executed, success float64 // -1 is unresolved, never a negative label
}

// Freeze the variables at admission. All prices here precede any fill.
func features(p Plan, mark *big.Rat) []float64 {
	ratio, _ := new(big.Rat).Quo(parsed(p.Price), mark).Float64()
	qty, _ := number(p.Quantity, true)
	if qty == nil {
		qty = new(big.Rat)
	}
	size, _ := new(big.Rat).Mul(qty, mark).Float64()
	fee, _ := number(p.FeeBps, true)
	rate, _ := fee.Float64()
	direction := 1.0
	if p.Regime == "downtrend" {
		direction = -1
	}
	return []float64{direction, math.Log(ratio) * direction, math.Log1p(size), rate, float64(p.LatencyMS) / float64(p.TTLMS), float64(p.TargetBps), float64(p.StopBps), math.Log(float64(p.HoldMS))}
}

func dataset(rows []Attempt, split ModelSplit) ([]observation, int) {
	out := []observation{}
	excluded := 0
	for _, a := range rows {
		if a.State == "abstained" {
			continue
		}
		o := observation{id: a.ID, regime: a.Regime, x: a.inputs, executed: -1, success: -1}
		switch {
		case a.AtMS >= split.TestMS:
			o.phase = 2
		case a.AtMS >= split.CalibrationMS:
			o.phase = 1
		}
		if (o.phase == 0 && a.horizon >= split.CalibrationMS) || (o.phase == 1 && a.horizon >= split.TestMS) {
			excluded++
			continue
		}
		if a.State == "unfilled" {
			o.executed = 0
		}
		if a.Filled != "" && parsed(a.Filled).Sign() > 0 {
			o.executed = 1
		}
		if a.State == "closed" {
			o.success = 0
			if parsed(a.ResultUSDT).Sign() > 0 {
				o.success = 1
			}
		}
		out = append(out, o)
	}
	return out, excluded
}

type sample struct {
	x []float64
	y float64
}
type logistic struct{ mean, scale, weights []float64 }

func (m logistic) score(x []float64) float64 {
	z := m.weights[0]
	for i, v := range x {
		z += m.weights[i+1] * ((v - m.mean[i]) / m.scale[i])
	}
	return z
}

func sigmoid(z float64) float64 { return 1 / (1 + math.Exp(-z)) }

// Fit L2-regularized logistic regression with training-only standardization.
// The separate one-variable fit on calibration logits is Platt scaling.
func fit(samples []sample) (logistic, error) {
	if len(samples) < 4 {
		return logistic{}, fmt.Errorf("need at least four labelled cases per fitting period")
	}
	d, n := len(samples[0].x), float64(len(samples))
	m := logistic{make([]float64, d), make([]float64, d), make([]float64, d+1)}
	var positives float64
	for _, s := range samples {
		positives += s.y
		for i, v := range s.x {
			m.mean[i] += v / n
		}
	}
	if positives == 0 || positives == n {
		return logistic{}, fmt.Errorf("both outcomes required in each fitting period")
	}
	for _, s := range samples {
		for i, v := range s.x {
			diff := v - m.mean[i]
			m.scale[i] += diff * diff / n
		}
	}
	for i, v := range m.scale {
		m.scale[i] = math.Sqrt(v)
		if m.scale[i] < 1e-10 {
			m.scale[i] = 1
		}
	}
	gradient := make([]float64, d+1)
	for range 400 {
		clear(gradient)
		for _, s := range samples {
			err := sigmoid(m.score(s.x)) - s.y
			gradient[0] += err
			for i, v := range s.x {
				gradient[i+1] += err * ((v - m.mean[i]) / m.scale[i])
			}
		}
		for i, g := range gradient {
			if i > 0 {
				g += 0.01 * n * m.weights[i]
			}
			m.weights[i] -= 0.2 * g / n
		}
	}
	return m, nil
}

func evaluate(rows []observation, success bool) (Evaluation, map[string]float64, error) {
	label := func(o observation) float64 {
		if success {
			return o.success
		}
		return o.executed
	}
	var e Evaluation
	var train, cal []sample
	// Laplace-smoothed naive baseline, conditional only on the regime.
	base := map[string][2]float64{}
	for _, o := range rows {
		y := label(o)
		if o.phase != 0 || y < 0 {
			continue
		}
		train = append(train, sample{o.x, y})
		v := base[o.regime]
		v[0] += y
		v[1]++
		base[o.regime] = v
	}
	m, err := fit(train)
	if err != nil {
		return e, nil, fmt.Errorf("training: %w", err)
	}
	for _, o := range rows {
		if o.phase == 1 && label(o) >= 0 {
			cal = append(cal, sample{[]float64{m.score(o.x)}, label(o)})
		}
	}
	calibrator, err := fit(cal)
	if err != nil {
		return e, nil, fmt.Errorf("calibration: %w", err)
	}
	e.Train, e.Calibration = len(train), len(cal)
	probs := map[string]float64{}
	var bins [10]Reliability
	for _, o := range rows {
		if o.phase != 2 {
			continue
		}
		p := sigmoid(calibrator.score([]float64{m.score(o.x)}))
		probs[o.id] = p
		y := label(o)
		if y < 0 {
			continue
		}
		v := base[o.regime]
		ref := (v[0] + 1) / (v[1] + 2)
		e.Test++
		e.Brier += (p - y) * (p - y)
		e.RegimeBrier += (ref - y) * (ref - y)
		bin := &bins[min(9, int(p*10))]
		bin.Count++
		bin.Probability += p
		bin.Observed += y
	}
	if e.Test == 0 {
		return e, nil, fmt.Errorf("no resolved test cases")
	}
	e.Brier /= float64(e.Test)
	e.RegimeBrier /= float64(e.Test)
	for _, bin := range bins {
		if bin.Count == 0 {
			continue
		}
		n := float64(bin.Count)
		bin.Probability /= n
		bin.Observed /= n
		// Wilson score interval for the observed frequency in this bin.
		const z = 1.96
		p := bin.Observed
		center := (p + z*z/(2*n)) / (1 + z*z/n)
		width := z * math.Sqrt(p*(1-p)/n+z*z/(4*n*n)) / (1 + z*z/n)
		bin.Lower, bin.Upper = max(0, center-width), min(1, center+width)
		e.Bins = append(e.Bins, bin)
	}
	return e, probs, nil
}

func compareModel(in Backtest, ref BacktestReport) (*ModelReport, error) {
	split := *in.Model
	if split.CalibrationMS <= 0 || split.TestMS <= split.CalibrationMS {
		return nil, fmt.Errorf("model requires 0 < calibration_ms < test_ms")
	}
	rows, excluded := dataset(ref.Attempts, split)
	m := &ModelReport{Split: split, Excluded: excluded}
	exec, pe, err := evaluate(rows, false)
	if err != nil {
		return nil, fmt.Errorf("execution model: %w", err)
	}
	win, pw, err := evaluate(rows, true)
	if err != nil {
		return nil, fmt.Errorf("success model: %w", err)
	}
	m.Execution, m.Success = exec, win
	keep := map[string]bool{}
	for _, o := range rows {
		if o.phase != 2 {
			continue
		}
		keep[o.id] = pe[o.id] >= 0.5 && pw[o.id] >= 0.5
		m.Predictions = append(m.Predictions, Prediction{o.id, o.regime, pe[o.id], pw[o.id], keep[o.id]})
	}
	// Re-run the selected subset so capital, risk and liquidity are shared
	// inside that counterfactual portfolio as well.
	in.Plans = append([]Plan(nil), in.Plans...)
	for i, p := range in.Plans {
		if p.AtMS >= split.TestMS && !keep[p.ID] {
			in.Plans[i].Regime = "filtered"
		}
	}
	filtered, err := executeBacktest(in)
	if err != nil {
		return nil, fmt.Errorf("filtered replay: %w", err)
	}
	m.ReferenceUSDT = decimal(new(big.Rat).Sub(parsed(ref.Summary.DifferenceUSDT), ref.testStart))
	m.FilteredUSDT = decimal(new(big.Rat).Sub(parsed(filtered.Summary.DifferenceUSDT), filtered.testStart))
	for _, regime := range []string{"uptrend", "downtrend"} {
		r := RegimeResult{Regime: regime}
		for _, p := range m.Predictions {
			if p.Regime == regime {
				r.Opportunities++
				if p.Selected {
					r.Selected++
				}
			}
		}
		if r.Opportunities == 0 {
			continue
		}
		sum := func(attempts []Attempt) string {
			total := new(big.Rat)
			for _, a := range attempts {
				if a.AtMS >= split.TestMS && a.Regime == regime && a.State == "closed" {
					total.Add(total, parsed(a.ResultUSDT))
				}
			}
			return decimal(total)
		}
		r.ReferenceUSDT, r.FilteredUSDT = sum(ref.Attempts), sum(filtered.Attempts)
		m.Results = append(m.Results, r)
	}
	return m, nil
}
