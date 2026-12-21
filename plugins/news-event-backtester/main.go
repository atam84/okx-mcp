package main

import (
	"errors"
	plugin "github.com/atam84/okx-mcp/sdk/go"
	"github.com/atam84/okx-mcp/sdk/go/news"
	"math"
)

type sample struct {
	Available int64        `json:"available_ms"`
	Points    []news.Point `json:"points"`
}
type input struct {
	History   []sample     `json:"history,omitempty"`
	Available int64        `json:"available_ms"`
	AsOf      int64        `json:"as_of_ms"`
	Minutes   int          `json:"minutes"`
	Cost      float64      `json:"cost_bps"`
	Points    []news.Point `json:"points"`
}
type output struct {
	Stats     *statistics `json:"history_stats,omitempty"`
	Entry     int64       `json:"entry_ms"`
	Exit      int64       `json:"exit_ms"`
	Net       float64     `json:"net_bps"`
	Benchmark float64     `json:"benchmark_bps"`
	Excess    float64     `json:"excess_bps"`
	Worst     float64     `json:"worst_bps"`
	Volume    *float64    `json:"volume_change,omitempty"`
}

func analyze(i input) (output, error) {
	var o output
	if i.Available <= 0 || i.Available > 1<<60 || i.Minutes < 1 || i.Minutes > 1999 || i.Cost < 0 || i.Cost >= 10000 || len(i.Points) > 2000 {
		return o, errors.New("invalid parameters")
	}
	o.Entry = (i.Available/60000 + 1) * 60000
	o.Exit = o.Entry + int64(i.Minutes)*60000
	if o.Exit > i.AsOf {
		return o, errors.New("future exit")
	}
	var start, end news.Point
	next := o.Entry
	prev := int64(0)
	fee := i.Cost / 10000
	for _, p := range i.Points {
		if p.MS <= prev || p.MS%60000 != 0 || p.Price <= 0 || p.Benchmark <= 0 || p.Volume < 0 {
			return o, errors.New("invalid minute close")
		}
		prev = p.MS
		if p.MS < o.Entry || p.MS > o.Exit {
			continue
		}
		if p.MS != next {
			return o, errors.New("missing minute")
		}
		if p.MS == o.Entry {
			start = p
		}
		end = p
		o.Net = (p.Price/start.Price*(1-fee)/(1+fee) - 1) * 10000
		o.Worst = math.Min(o.Worst, o.Net)
		next += 60000
	}
	if end.MS != o.Exit {
		return o, errors.New("incomplete window")
	}
	o.Benchmark = (end.Benchmark/start.Benchmark - 1) * 10000
	o.Excess = o.Net - o.Benchmark
	if start.Volume > 0 {
		v := end.Volume/start.Volume - 1
		o.Volume = &v
	}
	if len(i.History) > 0 {
		stats, err := summarize(i)
		if err != nil {
			return output{}, err
		}
		o.Stats = &stats
	}
	return o, nil
}
func main() { plugin.Main("news-event-backtester", analyze) }
