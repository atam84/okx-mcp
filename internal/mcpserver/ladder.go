package mcpserver

import (
	"context"
	"errors"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/ladder"
	"okx-mcp/internal/simulation"
)

// ladderPages bounds the OKX requests of one call, about 18,000 candles;
// a longer history is completed by the next calls or by data backfill.
const ladderPages = 60

type ladderInput struct {
	Instrument  string    `json:"instrument" jsonschema:"Spot USDT pair, e.g. OP-USDT"`
	Timeframe   string    `json:"timeframe,omitempty" jsonschema:"5m (default, closer to real fills) or 1h"`
	Days        int       `json:"days,omitempty" jsonschema:"days of history, 7 to 365, default 180"`
	AsOf        string    `json:"as_of,omitempty" jsonschema:"RFC 3339 end of the window, default now"`
	Offline     bool      `json:"offline,omitempty" jsonschema:"only read the local candle history, no exchange calls"`
	StepsPct    []float64 `json:"steps_pct,omitempty" jsonschema:"grid steps in percent, one run each, at most 6, default 1.5, 2 and 3"`
	CapitalUSDT float64   `json:"capital_usdt,omitempty" jsonschema:"starting value in USDT, default 100"`
	CorePct     *float64  `json:"core_pct,omitempty" jsonschema:"share of the capital kept as coins and never traded, 0 to 95, default 50"`
	Tiers       int       `json:"tiers,omitempty" jsonschema:"equal tiers sharing the rest, 1 to 50, default 4"`
	StartFrom   string    `json:"start_from,omitempty" jsonschema:"coins (default: the tiers hold coins and sell first), usdt (they hold USDT and buy first, one step apart under the start price) or mixed"`
	CoinPct     float64   `json:"coin_pct,omitempty" jsonschema:"with start_from mixed, the share of the tiers that start as coins, default 50"`
	Buyback     string    `json:"buyback,omitempty" jsonschema:"all (default: the buy-back spends the tier's whole USDT, so coins grow) or same_quantity (buys the sold quantity back and keeps the gain in USDT)"`
	StopPct     float64   `json:"stop_pct,omitempty" jsonschema:"rally stop: buy a sold tier back at market once the price is this percent above its sale; 0 (default) for none"`
	MakerBps    *float64  `json:"maker_bps,omitempty" jsonschema:"maker fee in basis points for the resting orders, default 8"`
	TakerBps    *float64  `json:"taker_bps,omitempty" jsonschema:"taker fee in basis points for rally stops, default 10"`
}

func ladderRequest(in ladderInput) (ladder.Request, error) {
	req := ladder.Request{Instrument: in.Instrument, Timeframe: in.Timeframe, Days: in.Days, Offline: in.Offline, Steps: in.StepsPct,
		Config: simulation.LadderConfig{CapitalUSDT: in.CapitalUSDT, CorePct: ladder.DefaultCorePct, Tiers: in.Tiers, StartFrom: in.StartFrom,
			CoinPct: in.CoinPct, Buyback: in.Buyback, StopPct: in.StopPct, MakerBps: ladder.DefaultMakerBps, TakerBps: ladder.DefaultTakerBps}}
	if in.AsOf != "" {
		at, err := time.Parse(time.RFC3339, in.AsOf)
		if err != nil {
			return req, errors.New("as_of must be an RFC 3339 timestamp")
		}
		req.AsOf = at
	}
	for _, v := range []struct {
		from *float64
		to   *float64
	}{{in.CorePct, &req.Config.CorePct}, {in.MakerBps, &req.Config.MakerBps}, {in.TakerBps, &req.Config.TakerBps}} {
		if v.from != nil {
			*v.to = *v.from
		}
	}
	return req, nil
}

func (s *service) backtestLadder(ctx context.Context, _ *mcp.CallToolRequest, in ladderInput) (*mcp.CallToolResult, ladder.Report, error) {
	req, err := ladderRequest(in)
	if err != nil {
		return nil, ladder.Report{}, err
	}
	sup := s.marketSupplier()
	sup.MaxPages = ladderPages
	r, err := ladder.Backtest(ctx, sup, req)
	return nil, r, err
}

func registerLadderTool(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "backtest_ladder",
		Description: "Backtest a Spot tier ladder on closed OKX candles, as okx-trading's strategy T: a core share is never traded and the rest is split into equal tiers. " +
			"A tier holding coins sells one step above the reference and rests its buy-back one step under the sale; when nothing is sold and the price falls a step, the reference follows it down. " +
			"Runs each step over the whole window and over each half, and compares with holding the coin: result, round trips per day, average gain per trip, coins gained, fees. " +
			"Candles come from the local store and missing ones are fetched from OKX's public market data, at most about 18,000 per call; call again or use okx-mcp data backfill for a longer history. " +
			"A simulation on past prices with simplified fills, not a forecast. No account access and no orders.",
		Annotations: annotations("Spot ladder backtest"),
	}, s.backtestLadder)
}
