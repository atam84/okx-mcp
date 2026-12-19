package dashboard

import (
	"bytes"
	"cmp"
	_ "embed"
	"fmt"
	"html/template"
	"slices"
	"time"

	"okx-mcp/internal/alerts"
	"okx-mcp/internal/history"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

type Account struct {
	Portfolio portfolio.Portfolio `json:"portfolio"`
	Positions []okx.Position      `json:"positions"`
}
type Report struct {
	Account
	Environment string
	Timeline    *history.Timeline
	Alerts      *alerts.State
}

//go:embed account.html
var accountSource string

var accountTemplate = template.Must(template.New("account").Funcs(template.FuncMap{
	"date": func(ms int64) string { return time.UnixMilli(ms).UTC().Format("02/01/2006 · 15:04") },
	"percent": func(p *string) string {
		if p == nil {
			return "—"
		}
		return *p + " %"
	},
	"value": func(p *string) string {
		if p == nil {
			return "—"
		}
		return *p
	},
}).Parse(accountSource))

func WriteAccount(path string, r Report) error {
	if r.Portfolio.GeneratedAt.IsZero() || r.Portfolio.AmountsHidden || r.Portfolio.QuoteCurrency != "USDT" {
		return fmt.Errorf("require dated portfolio valued in USDT with visible amounts")
	}
	data := struct {
		Report
		Date   string
		Graph  template.HTML
		Latest *history.Point
		Events []alerts.Event
	}{Report: r, Date: r.Portfolio.GeneratedAt.UTC().Format("02/01/2006 · 15:04")}
	if r.Timeline != nil {
		points, err := r.Timeline.Points()
		if err != nil {
			return err
		}
		data.Latest = &points[len(points)-1]
		// chart uses fixed markup and validated decimal numbers only.
		data.Graph = template.HTML(chart(points))
	}
	if r.Alerts != nil {
		data.Events = slices.Clone(r.Alerts.Events)
		slices.SortStableFunc(data.Events, func(a, b alerts.Event) int { return cmp.Compare(b.At, a.At) })
	}
	var buf bytes.Buffer
	if err := accountTemplate.Execute(&buf, data); err != nil {
		return err
	}
	return writeNew(path, buf.Bytes())
}
