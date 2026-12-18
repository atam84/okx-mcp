package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/orderbook"
)

type bookInput struct {
	Instrument string `json:"instrument" jsonschema:"Spot USDT pair such as BTC-USDT"`
	Depth      *int   `json:"depth,omitempty" jsonschema:"levels per side from 1 to 400, default 10"`
	Updates    *int   `json:"updates,omitempty" jsonschema:"wait for 0 to 50 updates after the snapshot, default 0; omit offline"`
	Offline    bool   `json:"offline,omitempty" jsonschema:"replay the latest successful capture for this pair, no network; historical data only"`
}

type bookOutput struct {
	Offline bool           `json:"offline" jsonschema:"true for historical replay only"`
	Book    orderbook.View `json:"book"`
}

func bookPath(demo bool, instrument string) (string, error) {
	dir := strings.TrimSpace(os.Getenv("OKX_BOOKS_DIR"))
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return "", fmt.Errorf("set OKX_BOOKS_DIR for local order books: %w", err)
		}
		dir = filepath.Join(base, "okx-mcp", "books")
	}
	mode := "live"
	if demo {
		mode = "demo"
	}
	return filepath.Join(dir, mode, instrument+".jsonl"), nil
}

func (s *service) getOrderBook(ctx context.Context, _ *mcp.CallToolRequest, in bookInput) (*mcp.CallToolResult, bookOutput, error) {
	out := bookOutput{Offline: in.Offline}
	err := s.readBook(ctx, in, func(v orderbook.View) error { out.Book = v; return nil })
	if err != nil {
		return nil, bookOutput{}, err
	}
	return nil, out, nil
}

type analyzeBookInput struct {
	Instrument string `json:"instrument" jsonschema:"Spot USDT pair such as BTC-USDT"`
	SizeUSDT   string `json:"size_usdt,omitempty" jsonschema:"positive decimal USDT budget to buy or gross proceeds to sell; mutually exclusive with quantity"`
	Quantity   string `json:"quantity,omitempty" jsonschema:"positive base asset quantity for both simulations; mutually exclusive with size_usdt"`
	BandBps    string `json:"band_bps,omitempty" jsonschema:"depth radius from midpoint in basis points, default 5"`
	Updates    *int   `json:"updates,omitempty" jsonschema:"0 to 50 increments after snapshot, default 10; omit offline"`
	Offline    bool   `json:"offline,omitempty" jsonschema:"analyze the last saved public book, without network access"`
}

type bookAnalysisOutput struct {
	Offline  bool               `json:"offline"`
	Analysis orderbook.Analysis `json:"analysis"`
}

func (s *service) analyzeOrderBook(ctx context.Context, _ *mcp.CallToolRequest, in analyzeBookInput) (*mcp.CallToolResult, bookAnalysisOutput, error) {
	var zero bookAnalysisOutput
	analyzer, err := orderbook.NewAnalyzer(in.SizeUSDT, in.Quantity, in.BandBps)
	if err != nil {
		return nil, zero, err
	}
	depth := orderbook.MaxDepth
	req := bookInput{Instrument: in.Instrument, Offline: in.Offline, Depth: &depth, Updates: in.Updates}
	if !req.Offline && req.Updates == nil {
		updates := 10
		req.Updates = &updates
	}
	if err := s.readBook(ctx, req, analyzer.Observe); err != nil {
		return nil, zero, err
	}
	result, err := analyzer.Result()
	if err != nil {
		return nil, zero, err
	}
	return nil, bookAnalysisOutput{Offline: in.Offline, Analysis: result}, nil
}

// readBook supplies verified views to both the raw and analytical tools.
func (s *service) readBook(ctx context.Context, in bookInput, emit func(orderbook.View) error) error {
	id, err := orderbook.NormalizePair(in.Instrument)
	if err != nil {
		return err
	}
	stream := orderbook.Stream{Instrument: id, Demo: s.opts.Demo, Depth: 10}
	if in.Depth != nil {
		stream.Depth = *in.Depth
	}
	if stream.Depth < 1 || stream.Depth > orderbook.MaxDepth {
		return errors.New("depth must be between 1 and 400")
	}
	if in.Updates != nil {
		if in.Offline {
			return errors.New("omit updates when replaying the last capture")
		}
		if *in.Updates < 0 || *in.Updates > 50 {
			return errors.New("updates must be between 0 and 50")
		}
		stream.Updates = *in.Updates
	}
	path, err := bookPath(stream.Demo, id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if in.Offline {
		file, err := os.Open(path)
		if os.IsNotExist(err) {
			return fmt.Errorf("no local order book capture for %s", id)
		}
		if err != nil {
			return err
		}
		defer file.Close()
		stream.Updates = -1
		return stream.Replay(ctx, file, emit)
	}
	// Never replace a known-good capture with a partial or interrupted one.
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".books-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	stream.Record = tmp
	err = stream.Watch(ctx, emit)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}
