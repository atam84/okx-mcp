package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/journal"
)

type reconcileInput struct {
	Expected   []journal.Expected `json:"expected,omitempty" jsonschema:"orders believed open, such as from the caller's own state (at most 1000); omitted: the open orders of the local journal"`
	FillsSince string             `json:"fills_since,omitempty" jsonschema:"YYYY-MM-DD or RFC 3339 time (UTC): OKX fills since then are checked against the journal; default 7 days ago"`
	FixJournal bool               `json:"fix_journal,omitempty" jsonschema:"after comparing, update the local journal from OKX with read-only requests; never changes the account"`
}

// ReconcileResult compares expected and actual open orders.
type ReconcileResult struct {
	Demo bool   `json:"demo_trading,omitempty"`
	AsOf string `json:"as_of"`
	journal.ReconcileReport
	JournalFix      *journal.SyncReport `json:"journal_fix,omitempty" jsonschema:"what fix_journal read and changed; the comparison above is from before the fix"`
	JournalFixError string              `json:"journal_fix_error,omitempty"`
	Hidden          bool                `json:"amounts_hidden,omitempty" jsonschema:"true when quantities and values were removed by the server's privacy setting"`
}

func (s *service) reconcileOrders(ctx context.Context, _ *mcp.CallToolRequest, in reconcileInput) (*mcp.CallToolResult, ReconcileResult, error) {
	var zero ReconcileResult
	var expected []datastore.JournalOrder
	if in.Expected != nil {
		var err error
		if expected, err = journal.ParseExpected(in.Expected); err != nil {
			return nil, zero, err
		}
	}
	var since time.Time
	if in.FillsSince != "" {
		from, _, err := journalWindow(in.FillsSince, "")
		if err != nil {
			return nil, zero, err
		}
		since = time.UnixMilli(from)
	}
	cfg, err := s.requireKey(ctx)
	if err != nil {
		return nil, zero, err
	}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, zero, err
	}
	report, err := s.reconcile(ctx, store, cfg.UID, expected, since)
	if err != nil {
		return nil, zero, err
	}
	out := ReconcileResult{Demo: s.opts.Demo, AsOf: s.opts.Now().UTC().Format(time.RFC3339), ReconcileReport: report, Hidden: s.opts.HideAmounts}
	if out.Hidden {
		out.HideAmounts()
	}
	if in.FixJournal {
		fix, err := s.syncJournal(ctx, store, cfg.UID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, zero, ctx.Err()
			}
			out.JournalFixError = err.Error()
		} else {
			out.JournalFix = &fix
		}
	}
	return nil, out, nil
}

// reconcile runs one comparison; it shares the journal lock with syncs so
// that a comparison never reads a half-written sync.
func (s *service) reconcile(ctx context.Context, store *datastore.Store, uid string, expected []datastore.JournalOrder, since time.Time) (journal.ReconcileReport, error) {
	s.journalMu.Lock()
	defer s.journalMu.Unlock()
	return journal.Reconcile(ctx, store, s.ex, journal.ReconcileOptions{Account: journal.Account(s.opts.Demo, uid), Expected: expected,
		FillsSince: since, Now: s.opts.Now, Pause: s.pause})
}

func registerReconcileTool(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "reconcile_orders",
		Description: "Compare the orders expected open (the local journal's, or a given list) with the open orders on OKX: " +
			"missing orders with OKX's final state (filled, canceled), unexpected open orders, differences of price, size, fill or state, " +
			"and recent OKX fills the journal has not recorded. Read-only requests; fix_journal then updates the local journal from OKX. " +
			"Never changes the account.",
		Annotations: annotations("Reconcile orders"),
	}, s.reconcileOrders)
}
