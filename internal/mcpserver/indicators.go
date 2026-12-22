package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/bars"
	"okx-mcp/internal/indicatorhistory"
	"okx-mcp/internal/indicators"
)

type analysisInput struct {
	Instrument string `json:"instrument" jsonschema:"Spot USDT instrument, e.g. ETH-USDT"`
	Timeframe  string `json:"timeframe,omitempty" jsonschema:"1m, 5m (default), 1h, 4h, 1d (UTC days) or 1d_okx (OKX days closing at 16:00 UTC)"`
	Limit      *int   `json:"limit,omitempty" jsonschema:"consecutive closed candles, 50 to 600, default 120, or 250 for get_spot_indicators"`
	AsOf       string `json:"as_of,omitempty" jsonschema:"RFC 3339 cutoff, defaults to now"`
	Offline    bool   `json:"offline,omitempty" jsonschema:"read only the local candle cache"`
}

type AnalysisWindow struct {
	Instrument string    `json:"instrument"`
	Timeframe  string    `json:"timeframe"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	Count      int       `json:"count"`
	Last       string    `json:"last_close"`
	DailyClose string    `json:"daily_close_utc,omitempty" jsonschema:"daily timeframes only: 00:00 for 1d, 16:00 for 1d_okx"`
}

func (s *service) analysisCandles(ctx context.Context, in analysisInput) (AnalysisWindow, []ClosedCandle, error) {
	var zero AnalysisWindow
	if in.Timeframe == "" {
		in.Timeframe = "5m"
	}
	limit := 120
	if in.Limit != nil {
		limit = *in.Limit
	}
	if limit < 50 || limit > 600 {
		return zero, nil, fmt.Errorf("limit must be from 50 to 600")
	}
	req, err := candleRequest(candlesInput{Instrument: in.Instrument, Timeframes: []string{in.Timeframe}, Limit: &limit, AsOf: in.AsOf, Offline: in.Offline}, s.opts.Now())
	if err != nil {
		return zero, nil, err
	}
	data, err := s.loadCandles(ctx, req)
	if err != nil {
		return zero, nil, err
	}
	series := data.Series[0]
	if !data.Complete {
		return zero, nil, fmt.Errorf("missing %d closed candles, first gap at %s", len(series.Missing), series.Missing[0].Format(time.RFC3339))
	}
	return AnalysisWindow{Instrument: data.Instrument, Timeframe: series.Timeframe, Start: series.Start, End: series.End, Count: limit, Last: series.Candles[limit-1].Close, DailyClose: series.DailyClose}, series.Candles, nil
}

type SpotIndicators struct {
	Window    AnalysisWindow `json:"window"`
	RSI       string         `json:"rsi_14"`
	ATR       string         `json:"atr_14"`
	EMA20     string         `json:"ema_20"`
	EMA50     string         `json:"ema_50"`
	MACD      string         `json:"macd_12_26"`
	Signal    string         `json:"signal_9"`
	Histogram string         `json:"histogram"`
	Upper     string         `json:"bollinger_upper"`
	Middle    string         `json:"bollinger_middle"`
	Lower     string         `json:"bollinger_lower"`
	SMA50     string         `json:"sma_50"`
	SMA200    string         `json:"sma_200,omitempty" jsonschema:"absent with fewer than 200 candles"`
	Volume    string         `json:"volume_ratio_20,omitempty" jsonschema:"last closed candle's USDT volume over the mean of the 20 before it"`
}

func (s *service) getSpotIndicators(ctx context.Context, _ *mcp.CallToolRequest, in analysisInput) (*mcp.CallToolResult, SpotIndicators, error) {
	// The default window is the one behind the stored values.
	if in.Limit == nil {
		window := indicators.Window
		in.Limit = &window
	}
	window, candles, err := s.analysisCandles(ctx, in)
	if err != nil {
		return nil, SpotIndicators{}, err
	}
	out, err := spotIndicators(candles)
	if err != nil {
		return nil, SpotIndicators{}, err
	}
	out.Window = window
	return nil, out, nil
}

func spotIndicators(candles []ClosedCandle) (SpotIndicators, error) {
	list := make([]indicators.Bar, len(candles))
	for i, c := range candles {
		for _, f := range []struct {
			to   *float64
			text string
		}{{&list[i].High, c.High}, {&list[i].Low, c.Low}, {&list[i].Close, c.Close}, {&list[i].VolumeUSDT, c.VolumeUSDT}} {
			*f.to, _ = strconv.ParseFloat(f.text, 64)
		}
	}
	v, ok := indicators.At(list)
	if !ok {
		return SpotIndicators{}, fmt.Errorf("at least %d closed candles are needed", indicators.Min)
	}
	text := func(v *float64) string {
		if v == nil {
			return ""
		}
		return indicators.Text(*v)
	}
	return SpotIndicators{
		RSI: text(&v.RSI14), ATR: text(v.ATR14), EMA20: text(&v.EMA20), EMA50: text(&v.EMA50), MACD: text(&v.MACD), Signal: text(&v.MACDSignal), Histogram: text(&v.MACDHistogram),
		Upper: text(&v.BollingerUpper), Middle: text(&v.SMA20), Lower: text(&v.BollingerLower), SMA50: text(&v.SMA50), SMA200: text(v.SMA200), Volume: text(v.VolumeRatio20),
	}, nil
}

type indicatorHistoryInput struct {
	Instrument string `json:"instrument" jsonschema:"Spot USDT pair, e.g. SOL-USDT"`
	Timeframe  string `json:"timeframe,omitempty" jsonschema:"5m, 1h (default), 4h, 1d (UTC days) or 1d_okx (OKX days closing at 16:00 UTC)"`
	Limit      int    `json:"limit,omitempty" jsonschema:"closed candles, 1 to 500, default 24"`
	AsOf       string `json:"as_of,omitempty" jsonschema:"RFC 3339 cutoff, defaults to now"`
	Current    bool   `json:"current,omitempty" jsonschema:"also give provisional values for the candle in progress at the last traded price; not with as_of or offline"`
	Offline    bool   `json:"offline,omitempty" jsonschema:"only read the local data store, no exchange calls"`
}

func (s *service) getIndicatorHistory(ctx context.Context, _ *mcp.CallToolRequest, in indicatorHistoryInput) (*mcp.CallToolResult, indicatorhistory.Report, error) {
	req := indicatorhistory.Request{Instrument: strings.ToUpper(strings.TrimSpace(in.Instrument)), Timeframe: in.Timeframe, Limit: in.Limit, Offline: in.Offline}
	if in.Limit == 0 {
		req.Limit = 24
	}
	if in.AsOf != "" {
		at, err := time.Parse(time.RFC3339, in.AsOf)
		if err != nil {
			return nil, indicatorhistory.Report{}, errors.New("as_of must be an RFC 3339 timestamp")
		}
		req.AsOf = at
	}
	if in.Current {
		if in.Offline || in.AsOf != "" {
			return nil, indicatorhistory.Report{}, errors.New("current needs the last traded price: leave as_of and offline out")
		}
		if !bars.SpotUSDT.MatchString(req.Instrument) {
			return nil, indicatorhistory.Report{}, errors.New("instrument must be a Spot USDT pair such as BTC-USDT")
		}
		t, err := s.ex.Ticker(ctx, req.Instrument)
		if err != nil {
			return nil, indicatorhistory.Report{}, err
		}
		if req.Price, err = strconv.ParseFloat(string(t.Last), 64); err != nil || !(req.Price > 0) {
			return nil, indicatorhistory.Report{}, errors.New("OKX returned no last price")
		}
	}
	r, err := indicatorhistory.Read(ctx, s.marketSupplier(), req)
	return nil, r, err
}

func registerIndicatorHistory(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_indicator_history",
		Description: "Indicators of the last closed candles of one Spot USDT pair, one row per candle: RSI, ATR, EMA 20/50, SMA 20/50/200, MACD, Bollinger bands and volume ratio, " +
			"with the crossings between them (MACD, EMA 20/50, close and SMA 200, RSI 30 and 70, Bollinger bands). Each value uses exactly 250 consecutive closed candles, " +
			"so it never changes. Values come from the local data store, where the daemon keeps them, or are computed from its candles; missing candles are fetched from OKX's public data. " +
			"Use get_spot_indicators for the last candle alone. Indicators describe past prices and are no trading signal by themselves. No account access.",
		Annotations: annotations("Spot indicator history"),
	}, s.getIndicatorHistory)
}
