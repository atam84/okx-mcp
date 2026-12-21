package main

import (
	"errors"
	plugin "github.com/atam84/okx-mcp/sdk/go"
	"github.com/atam84/okx-mcp/sdk/go/news"
	"math"
)

type input struct {
	Article news.Article `json:"article"`
	AsOf    int64        `json:"as_of_ms"`
	Before  *float64     `json:"before"`
	Current *float64     `json:"current"`
}
type output struct {
	Assets     []string            `json:"assets"`
	Class      news.Classification `json:"classification"`
	Reaction   *float64            `json:"reaction_bps,omitempty"`
	Assessment string              `json:"assessment"`
}

func analyze(i input) (output, error) {
	if !i.Article.KnownAt(i.AsOf) {
		return output{}, errors.New("unavailable article")
	}
	c := news.Classify(i.Article)
	out := output{Assets: news.Assets(i.Article), Class: c, Assessment: "INSUFFICIENT_DATA"}
	if i.Before == nil && i.Current == nil {
		return out, nil
	}
	if i.Before == nil || i.Current == nil || *i.Before <= 0 || *i.Current <= 0 {
		return output{}, errors.New("invalid prices")
	}
	r := (*i.Current / *i.Before - 1) * 10000
	if math.IsInf(r, 0) || math.IsNaN(r) {
		return output{}, errors.New("invalid reaction")
	}
	r = math.Round(r*1e6) / 1e6
	out.Reaction = &r
	if len(out.Assets) > 0 && c.Category != "OTHER" && !c.Uncertain {
		out.Assessment = "REVIEW"
	}
	return out, nil
}
func main() { plugin.Main("news-impact-analyzer", analyze) }
