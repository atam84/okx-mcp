package main

import (
	"encoding/json"
	"math"
	"strconv"
	"testing"
)

func TestOrthogonal(t *testing.T) {
	in := input{Names: []string{"a", "b"}, Factors: make([][]any, 2)}
	num := func(x int) json.Number { return json.Number(strconv.Itoa(x)) }
	for i := range 8 {
		a, b, r := 1-2*(i%2), 1-2*(i/2%2), 1-2*(i/4)
		in.Target = append(in.Target, num(2*a-3*b+r))
		in.Factors[0] = append(in.Factors[0], num(a))
		in.Factors[1] = append(in.Factors[1], num(b))
	}
	out, err := analyze(in)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(out["adjusted_r_squared"].(float64)-.9) > 1e-12 || out["durbin_watson"] != .5 || out["loadings"].(object)["b"] != -3.0 {
		t.Fatal(out)
	}
	in.Factors[1] = in.Factors[0]
	if _, err = analyze(in); err == nil {
		t.Fatal("singular")
	}
	in.Factors[1] = in.Factors[0][:7]
	if _, err = analyze(in); err == nil {
		t.Fatal("misaligned")
	}
}
func TestFactorLimit(t *testing.T) {
	if _, err := analyze(input{make([]any, 20), make([][]any, 11), make([]string, 11)}); err == nil {
		t.Fatal("11 factors")
	}
}
