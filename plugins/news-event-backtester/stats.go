package main

import (
	"errors"
	"sort"
)

type statistics struct {
	Count      int     `json:"count"`
	MeanNet    float64 `json:"mean_net_bps"`
	Median     float64 `json:"median_net_bps"`
	MeanExcess float64 `json:"mean_excess_bps"`
	Positive   int     `json:"positive"`
	Small      bool    `json:"small_sample"`
}

func summarize(i input) (statistics, error) {
	n := len(i.History)
	var s statistics
	if n < 1 || n > 100 {
		return s, errors.New("invalid sample count")
	}
	s.Count = n
	s.Small = n < 30
	results := make([]float64, 0, n)
	var last int64
	for _, h := range i.History {
		past, err := analyze(input{Available: h.Available, AsOf: i.Available, Minutes: i.Minutes, Cost: i.Cost, Points: h.Points})
		if err != nil || past.Entry <= last {
			return s, errors.New("history must be ordered, complete and disjoint")
		}
		last = past.Exit
		results = append(results, past.Net)
		s.MeanNet += past.Net / float64(n)
		s.MeanExcess += past.Excess / float64(n)
		if past.Net > 0 {
			s.Positive++
		}
	}
	sort.Float64s(results)
	s.Median = (results[(n-1)/2] + results[n/2]) / 2
	return s, nil
}
