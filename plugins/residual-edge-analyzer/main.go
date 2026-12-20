package main

import (
	"encoding/json"
	"errors"
	"github.com/atam84/okx-mcp/sdk/go"
	"math"
	"strings"
)

const id = "residual-edge-analyzer"
const eps = 1e-12

type object = map[string]any
type matrix = [][]float64
type input struct {
	Target  []any    `json:"strategy_returns"`
	Factors [][]any  `json:"factor_columns"`
	Names   []string `json:"factor_names"`
}

var invalid = errors.New("invalid or singular regression")

func zeros(n, m int) matrix {
	a := make(matrix, n)
	for i := range a {
		a[i] = make([]float64, m)
	}
	return a
}

// Compensated accumulation, as in Python 3.12 sum over floats.
func sum(n int, term func(int) float64) float64 {
	var hi, lo float64
	for i := range n {
		x := term(i)
		v := hi + x
		if math.Abs(hi) >= math.Abs(x) {
			lo += (hi - v) + x
		} else {
			lo += (x - v) + hi
		}
		hi = v
	}
	return hi + lo
}
func mean(x []float64) float64 {
	return sum(len(x), func(i int) float64 { return x[i] }) / float64(len(x))
}
func sq(x float64) float64 { return x * x }
func squares(x []float64, mu float64) float64 {
	return sum(len(x), func(i int) float64 { return sq(x[i] - mu) })
}
func transpose(x matrix) matrix {
	a := zeros(len(x[0]), len(x))
	for i, row := range x {
		for j, v := range row {
			a[j][i] = v
		}
	}
	return a
}
func multiply(a, b matrix) matrix {
	c := zeros(len(a), len(b[0]))
	for i := range c {
		for j := range c[i] {
			c[i][j] = sum(len(b), func(k int) float64 { return a[i][k] * b[k][j] })
		}
	}
	return c
}

// Reduce [X'X | I | X'y] using partial pivoting.
func solve(x matrix, y []float64) ([]float64, matrix, float64, error) {
	xt := transpose(x)
	a := multiply(xt, x)
	p := len(a)
	for i := range a {
		a[i] = append(a[i], make([]float64, p+1)...)
		a[i][p+i] = 1
		a[i][2*p] = sum(len(y), func(k int) float64 { return xt[i][k] * y[k] })
	}
	lo, hi := math.Inf(1), 0.0
	for j := range p {
		best := j
		for k := j + 1; k < p; k++ {
			if math.Abs(a[k][j]) > math.Abs(a[best][j]) {
				best = k
			}
		}
		a[j], a[best] = a[best], a[j]
		pivot := a[j][j]
		if math.Abs(pivot) <= eps {
			return nil, nil, 0, invalid
		}
		lo = min(lo, math.Abs(pivot))
		hi = max(hi, math.Abs(pivot))
		for k := range a[j] {
			a[j][k] /= pivot
		}
		for i, row := range a {
			m := row[j]
			if i == j || math.Abs(m) <= eps {
				continue
			}
			for k := range row {
				row[k] -= m * a[j][k]
			}
		}
	}
	beta := make([]float64, p)
	for i, row := range a {
		beta[i] = row[2*p]
		a[i] = row[p : 2*p]
	}
	return beta, a, lo / hi, nil
}

type fit struct {
	x, inv, transform                         matrix
	beta, explained, fitted, residual, active []float64
	ratio, r2                                 float64
}

func regress(y []float64, columns matrix) (fit, error) {
	n, p := len(y), len(columns)+1
	f := fit{x: zeros(n, p), transform: zeros(p, p)}
	f.transform[0][0] = 1
	for i := range n {
		f.x[i][0] = 1
	}
	for j, col := range columns {
		mu := mean(col)
		sd := math.Sqrt(squares(col, mu) / float64(n))
		if sd <= eps || math.IsInf(sd, 0) {
			return fit{}, invalid
		}
		f.transform[0][j+1], f.transform[j+1][j+1] = -mu/sd, 1/sd
		for i, v := range col {
			f.x[i][j+1] = (v - mu) / sd
		}
	}
	b, inv, ratio, err := solve(f.x, y)
	if err != nil {
		return fit{}, err
	}
	f.inv, f.ratio = inv, ratio
	for _, row := range f.transform {
		f.beta = append(f.beta, sum(p, func(j int) float64 { return row[j] * b[j] }))
	}
	for i, v := range y {
		base := sum(len(columns), func(k int) float64 { return f.beta[k+1] * columns[k][i] })
		pred := base + f.beta[0]
		f.explained = append(f.explained, base)
		f.fitted = append(f.fitted, pred)
		f.active = append(f.active, v-base)
		f.residual = append(f.residual, v-pred)
	}
	total := squares(y, mean(y))
	if total <= float64(n)*(eps*eps) || math.IsInf(total, 0) {
		return fit{}, invalid
	}
	f.r2 = 1 - squares(f.residual, 0)/total
	if math.IsNaN(f.r2) || math.IsInf(f.r2, 0) {
		return fit{}, invalid
	}
	return f, nil
}
func (f fit) covariance(lags int) matrix {
	n, p := len(f.x), len(f.beta)
	meat := zeros(p, p)
	for i, row := range f.x {
		for j, a := range row {
			for k, b := range row {
				meat[j][k] += sq(f.residual[i]) * a * b
			}
		}
	}
	for lag := 1; lag <= lags; lag++ {
		weight := 1 - float64(lag)/float64(lags+1)
		for i := lag; i < n; i++ {
			a, b := f.x[i], f.x[i-lag]
			prod := f.residual[i] * f.residual[i-lag]
			for j := range p {
				for k := range p {
					meat[j][k] += weight * prod * (a[j]*b[k] + b[j]*a[k])
				}
			}
		}
	}
	for _, row := range meat {
		for j := range row {
			row[j] *= float64(n) / float64(n-p)
		}
	}
	cov := multiply(multiply(f.inv, meat), f.inv)
	return multiply(multiply(f.transform, cov), transpose(f.transform))
}
func vif(cols matrix, j int) any {
	if len(cols) == 1 {
		return 1.0
	}
	var others matrix
	for i, col := range cols {
		if i != j {
			others = append(others, col)
		}
	}
	aux, err := regress(cols[j], others)
	if err != nil || aux.r2 >= 1-1e-10 {
		return nil
	}
	return 1 / (1 - aux.r2)
}
func analyze(in input) (object, error) {
	n, p := len(in.Target), len(in.Names)+1
	if p < 2 || p > 11 || p != len(in.Factors)+1 || n <= p {
		return nil, invalid
	}
	seen := map[string]bool{}
	for _, name := range in.Names {
		key := strings.TrimSpace(name)
		if key == "" || seen[key] || strings.EqualFold(key, "intercept") {
			return nil, invalid
		}
		seen[key] = true
	}
	series := zeros(p, n)
	for i, row := range append([][]any{in.Target}, in.Factors...) {
		if len(row) != n {
			return nil, invalid
		}
		for j, v := range row {
			num, _ := v.(json.Number)
			x, err := num.Float64()
			if err != nil {
				return nil, invalid
			}
			series[i][j] = x
		}
	}
	cols := series[1:]
	f, err := regress(series[0], cols)
	if err != nil {
		return nil, err
	}
	lags := min(n-1, int(4*math.Pow(float64(n)/100, 2.0/9)))
	cov := f.covariance(lags)
	coefficients := []object{}
	loadings, inflation := object{}, object{}
	for i, name := range append([]string{"intercept"}, in.Names...) {
		se := math.Sqrt(max(0, cov[i][i]))
		var stat any
		if se > eps {
			stat = f.beta[i] / se
		}
		coefficients = append(coefficients, object{"name": name, "estimate": f.beta[i], "hac_standard_error": se, "t_stat": stat})
		if i > 0 {
			loadings[name] = f.beta[i]
			inflation[name] = vif(cols, i-1)
		}
	}
	r := f.residual
	mu := mean(r)
	centered := squares(r, mu)
	var ac, dw any
	if centered > float64(n)*(eps*eps) {
		ac = sum(n-1, func(i int) float64 { return (r[i+1] - mu) * (r[i] - mu) }) / centered
	}
	if den := squares(r, 0); den > float64(n)*(eps*eps) {
		dw = sum(n-1, func(i int) float64 { return sq(r[i+1] - r[i]) }) / den
	}
	return object{
		"observation_count": n, "coefficients": coefficients, "intercept": f.beta[0], "loadings": loadings,
		"r_squared": f.r2, "adjusted_r_squared": 1 - (1-f.r2)*(float64(n-1)/float64(n-p)),
		"hac_lags": lags, "pivot_ratio": f.ratio, "residuals": r, "active_returns": f.active,
		"baseline_explained_returns": f.explained, "fitted_returns": f.fitted,
		"residual_volatility_periodic":     math.Sqrt(centered / float64(n-1)),
		"lag_one_residual_autocorrelation": ac, "durbin_watson": dw, "vif": inflation}, nil
}
func main() { plugin.Main(id, analyze) }
