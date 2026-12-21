package worth

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/okx"
	"okx-mcp/internal/portfolio"
)

// MinGap is the shortest time between two snapshots taken from OKX: a
// report asked again within it reuses the last one.
const MinGap = 5 * time.Minute

// FromPortfolio turns a valued portfolio into a snapshot. The prices of
// the benchmark's assets that are no longer held come from the graph.
func FromPortfolio(p portfolio.Portfolio, graph portfolio.Graph, benchmark []string, now time.Time) datastore.EquitySnapshot {
	s := datastore.EquitySnapshot{TsMS: now.UnixMilli(), Source: "okx", Value: p.TotalEstimatedUSDT,
		Holdings: map[string]string{}, Prices: map[string]string{}, Partial: p.PartialValuation || len(p.Warnings) > 0}
	wallets := map[string]*big.Rat{portfolio.TradingWallet: new(big.Rat), portfolio.FundingWallet: new(big.Rat), portfolio.SavingsWallet: new(big.Rat)}
	for _, h := range p.Holdings {
		s.Holdings[h.Asset] = h.Quantity
		if h.PriceUSDT == nil {
			continue
		}
		s.Prices[h.Asset] = *h.PriceUSDT
		price, _ := rat(*h.PriceUSDT)
		for _, w := range h.Wallets {
			q, ok := rat(w.Quantity)
			if t, known := wallets[w.Wallet]; ok && known {
				t.Add(t, new(big.Rat).Mul(q, price))
			}
		}
	}
	for _, asset := range benchmark {
		if _, ok := s.Prices[asset]; ok || asset == USDT {
			continue
		}
		if rate, _, ok := graph.QuoteRate(asset); ok {
			s.Prices[asset] = portfolio.FormatRate(rate)
		}
	}
	s.Trading, s.Funding = fmtRat(wallets[portfolio.TradingWallet]), fmtRat(wallets[portfolio.FundingWallet])
	s.Earn = fmtRat(wallets[portfolio.SavingsWallet])
	var notes []string
	if len(p.UnpricedAssets) > 0 {
		notes = append(notes, "unpriced: "+strings.Join(p.UnpricedAssets, ", "))
	}
	notes = append(notes, p.Warnings...)
	s.Note = strings.Join(notes, "; ")
	return s
}

// Benchmark lists the assets the benchmark holds: the baseline's and the
// coins put in or taken out.
func Benchmark(b Baseline, flows []datastore.CashFlow) []string {
	seen := map[string]bool{}
	var out []string
	add := func(a string) {
		if a != "" && a != USDT && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	for a := range b.Holdings {
		add(a)
	}
	for _, f := range flows {
		add(f.Ccy)
	}
	return out
}

// PortfolioReader reads the balances and public prices a snapshot needs.
type PortfolioReader interface {
	Balance(ctx context.Context) (okx.AccountBalance, error)
	FundingBalances(ctx context.Context) ([]okx.FundingBalance, error)
	SavingsBalances(ctx context.Context) ([]okx.SavingsBalance, error)
	Instruments(ctx context.Context, instType string) ([]okx.Instrument, error)
	Tickers(ctx context.Context, instType string) ([]okx.Ticker, error)
}

// LoadPortfolio values Trading, Funding and Simple Earn Flexible together,
// as get_portfolio does.
func LoadPortfolio(ctx context.Context, ex PortfolioReader, now time.Time) (portfolio.Portfolio, portfolio.Graph, error) {
	trading, err := ex.Balance(ctx)
	if err != nil {
		return portfolio.Portfolio{}, nil, fmt.Errorf("trading account: %w", err)
	}
	funding, err := ex.FundingBalances(ctx)
	if err != nil {
		return portfolio.Portfolio{}, nil, fmt.Errorf("funding account: %w", err)
	}
	wallets := []portfolio.Wallet{
		{Name: portfolio.TradingWallet, Balances: portfolio.TradingBalances(trading)},
		{Name: portfolio.FundingWallet, Balances: portfolio.FundingBalances(funding)},
	}
	var warnings []string
	if savings, err := ex.SavingsBalances(ctx); err != nil {
		warnings = append(warnings, fmt.Sprintf("Simple Earn Flexible balances could not be read and are not in the total: %v", err))
	} else {
		wallets = append(wallets, portfolio.Wallet{Name: portfolio.SavingsWallet, Balances: portfolio.SavingsBalances(savings)})
	}
	instruments, err := ex.Instruments(ctx, okx.InstSpot)
	if err != nil {
		return portfolio.Portfolio{}, nil, fmt.Errorf("instruments: %w", err)
	}
	tickers, err := ex.Tickers(ctx, okx.InstSpot)
	if err != nil {
		return portfolio.Portfolio{}, nil, fmt.Errorf("tickers: %w", err)
	}
	graph := portfolio.MakeGraph(instruments, tickers)
	p, err := portfolio.BuildPortfolio(wallets, graph, now)
	if err != nil {
		return portfolio.Portfolio{}, nil, err
	}
	p.Warnings = append(p.Warnings, warnings...)
	return p, graph, nil
}

// CandleReader reads public candles.
type CandleReader interface {
	HistoryCandles(ctx context.Context, instID, bar string, after int64, limit int) ([]okx.Candle, error)
}

// CandlePrice prices an asset at a time by the close of the one-minute
// USDT candle that contains it.
func CandlePrice(ex CandleReader) PriceAt {
	return func(ctx context.Context, asset string, t time.Time) (*big.Rat, error) {
		list, err := ex.HistoryCandles(ctx, asset+"-USDT", "1m", t.UnixMilli()+1, 1)
		if err != nil {
			return nil, err
		}
		if len(list) == 0 || t.UnixMilli()-list[0].OpenMS >= time.Minute.Milliseconds() {
			return nil, errors.New("no candle at that time")
		}
		price, ok := rat(list[0].Close)
		if !ok {
			return nil, errors.New("invalid candle")
		}
		return price, nil
	}
}
