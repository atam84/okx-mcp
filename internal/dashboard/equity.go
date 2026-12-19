package dashboard

import (
	"fmt"
	"math/big"
	"strings"
	"time"

	"okx-mcp/internal/history"
)

func amount(s string) *big.Rat { x, _ := new(big.Rat).SetString(s); return x }

// chart receives validated points from history.Timeline.Points. Only numeric
// coordinates and formatted timestamps are inserted into the SVG.
func chart(points []history.Point) string {
	if len(points) == 0 {
		return ""
	}
	lo, hi := amount(points[0].Value), amount(points[0].Value)
	for _, p := range points {
		for _, s := range []string{p.Value, p.Adjusted} {
			v := amount(s)
			if v.Cmp(lo) < 0 {
				lo = v
			}
			if v.Cmp(hi) > 0 {
				hi = v
			}
		}
	}
	span := new(big.Rat).Sub(hi, lo)
	first, last := points[0].At, points[len(points)-1].At
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 900 340" role="img" aria-label="Capital Trading en USD, brut et corrigé des flux" font-family="system-ui,sans-serif" font-size="14" fill="#193345"><rect width="900" height="340" rx="12" fill="#f6fafb"/><text x="28" y="31" font-weight="700">Capital Trading · USD</text><text x="540" y="31" fill="#1657b5">● Brut</text><text x="650" y="31" fill="#08735e">● Corrigé des flux</text>`)
	for i := 0; i <= 4; i++ {
		v := new(big.Rat).Mul(span, big.NewRat(int64(i), 4))
		y := 270 - i*50
		fmt.Fprintf(&b, `<path d="M160 %dH865" stroke="#d8e1e7"/><text x="146" y="%d" text-anchor="end">%.8g</text>`, y, y+5, new(big.Float).SetRat(v.Add(v, lo)))
	}
	for k, color := range []string{"#1657b5", "#08735e"} {
		var line strings.Builder
		for _, p := range points {
			x := 160 + 705*float64(p.At-first)/float64(max(1, last-first))
			raw := p.Value
			if k == 1 {
				raw = p.Adjusted
			}
			v := new(big.Rat).Sub(amount(raw), lo)
			frac := 0.5
			if span.Sign() != 0 {
				frac, _ = v.Quo(v, span).Float64()
			}
			y := 270 - 200*frac
			fmt.Fprintf(&line, "%.2f,%.2f ", x, y)
			fmt.Fprintf(&b, `<circle cx="%.2f" cy="%.2f" r="3" fill="%s"><title>%s · %s USD</title></circle>`, x, y, color, time.UnixMilli(p.At).UTC().Format(time.RFC3339), raw)
		}
		dash := ""
		if k == 1 {
			dash = `stroke-dasharray="7 4"`
		}
		fmt.Fprintf(&b, `<polyline points="%s" fill="none" stroke="%s" stroke-width="2.5" %s/>`, line.String(), color, dash)
	}
	fmt.Fprintf(&b, `<text x="160" y="312">%s UTC</text><text x="865" y="312" text-anchor="end">%s UTC</text></svg>`, time.UnixMilli(first).UTC().Format("2006-01-02 15:04"), time.UnixMilli(last).UTC().Format("2006-01-02 15:04"))
	return b.String()
}

func WriteChart(path string, t history.Timeline) error {
	points, err := t.Points()
	if err != nil {
		return err
	}
	return writeNew(path, []byte(chart(points)))
}
