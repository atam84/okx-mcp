package mcpserver

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/journal"
	"okx-mcp/internal/worth"
)

type equityInput struct {
	By      string `json:"by,omitempty" jsonschema:"day (default) or month: each row closes on the period's last snapshot"`
	Since   string `json:"since,omitempty" jsonschema:"YYYY-MM-DD or RFC 3339 time (UTC): first period shown"`
	Until   string `json:"until,omitempty" jsonschema:"YYYY-MM-DD (excluded) or RFC 3339 time"`
	Limit   int    `json:"limit,omitempty" jsonschema:"latest periods shown: default 31 days or 24 months, at most 400"`
	Offline bool   `json:"offline,omitempty" jsonschema:"report from the stored history, without reading the account"`
}

// EquityReportResult follows the account's value against the money in.
type EquityReportResult struct {
	Demo         bool                `json:"demo_trading,omitempty"`
	AsOf         string              `json:"as_of"`
	Recorded     bool                `json:"snapshot_recorded" jsonschema:"a snapshot was taken now; false offline or within 5 minutes of the last one"`
	Detection    *worth.DetectReport `json:"detection,omitempty" jsonschema:"what the read of OKX's deposit and withdrawal histories found"`
	CollectError string              `json:"collect_error,omitempty" jsonschema:"the account could not be read: the report comes from the stored history"`
	worth.Report
	Method []string `json:"method"`
	Hidden bool     `json:"amounts_hidden,omitempty" jsonschema:"true when amounts were removed by the server's privacy setting; percentages stay"`
}

var equityMethod = []string{
	"value = Trading + Funding + Simple Earn Flexible at last Spot prices, as get_portfolio",
	"money in = the baseline at its own prices + deposits - withdrawals, each at its USDT value on arrival",
	"hold = the baseline holdings and every deposit kept as it came (a coin deposit stays that coin), at the period's prices, as okx-trading track.py",
	"market = hold - money in; trading = value - hold; result = value - money in = market + trading",
	"detected deposits and withdrawals count only after the user accepts them with okx-mcp value flows -accept; P2P and card purchases must be declared",
}

func (s *service) getEquityReport(ctx context.Context, _ *mcp.CallToolRequest, in equityInput) (*mcp.CallToolResult, EquityReportResult, error) {
	var zero EquityReportResult
	by := strings.ToLower(strings.TrimSpace(in.By))
	if by == "" {
		by = "day"
	}
	if by != "day" && by != "month" {
		return nil, zero, errors.New("by must be day or month")
	}
	limit := in.Limit
	switch {
	case limit == 0 && by == "day":
		limit = 31
	case limit == 0:
		limit = 24
	case limit < 0 || limit > 400:
		return nil, zero, errors.New("limit must be between 1 and 400")
	}
	from, to, err := journalWindow(in.Since, in.Until)
	if err != nil {
		return nil, zero, err
	}
	cfg, err := s.requireKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, zero, err
	}
	account := journal.Account(s.opts.Demo, cfg.UID)
	now := s.opts.Now()
	out := EquityReportResult{Demo: s.opts.Demo, AsOf: now.UTC().Format(time.RFC3339), Method: equityMethod}
	if !in.Offline {
		if err := s.collectEquity(ctx, account, &out); err != nil {
			return nil, zero, err
		}
	}
	report, err := worth.Assemble(ctx, store, account, worth.Options{By: by, From: from, To: to, Limit: limit})
	if err != nil {
		return nil, zero, err
	}
	out.Report = report
	if s.opts.HideAmounts {
		out.Hidden = true
		out.HideAmounts()
	}
	return nil, out, nil
}

// collectEquity takes a snapshot of the account and reads its deposits and
// withdrawals since the baseline. A failed read leaves the stored history
// to report from; only a canceled request stops.
func (s *service) collectEquity(ctx context.Context, account string, out *EquityReportResult) error {
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	store, err := s.dataStore(ctx)
	if err != nil {
		return err
	}
	var failures []string
	if p, m, err := s.loadPortfolio(ctx); err != nil {
		failures = append(failures, err.Error())
	} else if out.Recorded, err = worth.Record(ctx, store, account, p, m.graph, s.opts.Now()); err != nil {
		failures = append(failures, err.Error())
	}
	since, err := worth.DetectSince(ctx, store, account, s.opts.Now())
	if err == nil {
		var report worth.DetectReport
		report, err = worth.Detect(ctx, store, s.ex, worth.DetectOptions{Account: account, Since: since, Price: worth.CandlePrice(s.ex), Pause: s.pause})
		out.Detection = &report
	}
	if err != nil {
		failures = append(failures, err.Error())
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	out.CollectError = strings.Join(failures, "; ")
	return nil
}

func registerEquityTool(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_equity_report",
		Description: "Account value against the money put in, by day or month: value (Trading, Funding, Simple Earn Flexible), money in, " +
			"result, and its split into a market part (holding the baseline and deposits) and a trading part, as okx-trading track.py. " +
			"Unless offline, takes a snapshot and reads the deposit and withdrawal histories (read-only requests; only currency, amount, " +
			"time and state are kept). Detected flows count once the user accepts them in the terminal. Never changes the account.",
		Annotations: annotations("Equity report"),
	}, s.getEquityReport)
}
