package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/daemon"
	"okx-mcp/internal/datastore"
	"okx-mcp/internal/watch"
)

// WatchEntry is one watch-list entry as the tools show it.
type WatchEntry struct {
	ID         string   `json:"id"`
	Instrument string   `json:"instrument" jsonschema:"a Spot USDT pair, or * for every pair with an open order in the journal"`
	Detectors  []string `json:"detectors" jsonschema:"NAME[:ARG...][@info|@action], or plugin:ID[@info|@action] for a detector plugin"`
	// PluginParams are the parameters of its plugin detectors, by plugin ID.
	PluginParams map[string]map[string]any `json:"plugin_params,omitempty" jsonschema:"parameters of the plugin detectors, by plugin ID"`
	Source       string                    `json:"source" jsonschema:"user, agent or scanner"`
	Note         string                    `json:"note,omitempty"`
	Tags         []string                  `json:"tags,omitempty" jsonschema:"order tags or strategies the entry follows"`
	Held         bool                      `json:"held" jsonschema:"rises and spikes of a held pair are action events"`
	Paused       bool                      `json:"paused"`
	Added        string                    `json:"added"`
	Expires      string                    `json:"expires,omitempty" jsonschema:"empty: never expires"`
	LastPass     string                    `json:"last_pass,omitempty"`
	LastError    string                    `json:"last_error,omitempty" jsonschema:"why the last pass could not read or evaluate this entry"`
}

// WatchRunner is the process that runs the passes, if any.
type WatchRunner struct {
	Running   bool     `json:"running" jsonschema:"a daemon or watch serve holds the store's lease"`
	Owner     string   `json:"owner,omitempty"`
	LastPass  string   `json:"last_pass,omitempty"`
	LastOK    bool     `json:"last_pass_ok"`
	NewEvents int      `json:"last_pass_events"`
	Errors    []string `json:"last_pass_errors,omitempty"`
	Blind     bool     `json:"blind" jsonschema:"no pass for longer than usual, or passes without market data: the absence of events then proves nothing"`
	SeenSince string   `json:"seen_until,omitempty" jsonschema:"with blind, the last time the watch saw the market"`
	Warning   string   `json:"warning,omitempty"`
}

// WatchListResult answers watch_list.
type WatchListResult struct {
	Entries     []WatchEntry `json:"entries"`
	Runner      WatchRunner  `json:"runner"`
	LastEventID int64        `json:"last_event_id" jsonschema:"the newest event ID, a cursor for get_watch_events"`
	CanChange   bool         `json:"can_change" jsonschema:"watch_add, watch_remove, watch_pause and ack_watch_event are enabled on this server"`
	Note        string       `json:"note,omitempty"`
}

type watchEventsInput struct {
	After      int64  `json:"after,omitempty" jsonschema:"event ID cursor: return the events after it, 0 from the oldest kept (90 days)"`
	Since      string `json:"since,omitempty" jsonschema:"only events from this time, YYYY-MM-DD or RFC 3339 UTC"`
	Severity   string `json:"severity,omitempty" jsonschema:"info or action"`
	Instrument string `json:"instrument,omitempty" jsonschema:"such as SOL-USDT"`
	Kind       string `json:"kind,omitempty" jsonschema:"price-cross, big-move, oversold-dip, overbought-spike, volume-spike, daily-close-level, regime-flip, news-risk, order-touch, range-swing, watch-blind, watch-restored, or a kind of a detector plugin such as tier-sell or swing-entry-due"`
	Limit      int    `json:"limit,omitempty" jsonschema:"at most this many events, 1 to 500, default 100"`
	Unacked    bool   `json:"unacked,omitempty" jsonschema:"only events not yet acknowledged"`
}

// WatchEvent is one recorded event.
type WatchEvent struct {
	ID         int64          `json:"id"`
	Time       string         `json:"time"`
	Entry      string         `json:"entry"`
	Instrument string         `json:"instrument"`
	Detector   string         `json:"detector"`
	Kind       string         `json:"kind"`
	Severity   string         `json:"severity" jsonschema:"action means the agent should look now; info does not"`
	Message    string         `json:"message"`
	Key        string         `json:"dedupe_key" jsonschema:"the same key repeats only after its cooldown"`
	Data       map[string]any `json:"data" jsonschema:"the measures behind the event"`
	Acked      string         `json:"acked,omitempty" jsonschema:"when the event was acknowledged, empty if not"`
	AckOrigin  string         `json:"ack_origin,omitempty" jsonschema:"cli (the user's terminal) or mcp"`
	AckNote    string         `json:"ack_note,omitempty"`
}

// WatchEventsResult answers get_watch_events.
type WatchEventsResult struct {
	Events      []WatchEvent `json:"events"`
	NextAfter   int64        `json:"next_after" jsonschema:"pass as after to read the following events"`
	More        bool         `json:"more" jsonschema:"more events match after next_after"`
	Warning     string       `json:"warning,omitempty" jsonschema:"set when the watch is blind: it runs no pass or gets no market data, so the absence of events proves nothing"`
	LastEventID int64        `json:"last_event_id"`
}

func stamp(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

func entryView(e watch.Entry) WatchEntry {
	specs := make([]string, len(e.Specs))
	for i, d := range e.Specs {
		specs[i] = d.String()
	}
	if len(specs) == 0 && e.Detectors != "" {
		specs = watch.StoredSpecs(e.Detectors)
	}
	var params map[string]map[string]any
	for id, raw := range e.PluginParams() {
		var obj map[string]any
		if json.Unmarshal(raw, &obj) == nil {
			if params == nil {
				params = map[string]map[string]any{}
			}
			params[id] = obj
		}
	}
	return WatchEntry{ID: e.ID, Instrument: e.Instrument, Detectors: specs, PluginParams: params, Source: e.Source, Note: e.Note, Tags: e.Tags,
		Held: e.Held, Paused: e.Paused, Added: stamp(e.AddedMS), Expires: stamp(e.ExpiresMS), LastPass: stamp(e.LastPassMS), LastError: e.LastError}
}

func (s *service) watchList(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, WatchListResult, error) {
	out := WatchListResult{Entries: []WatchEntry{}}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, out, err
	}
	list, err := watch.Load(ctx, store)
	if err != nil {
		return nil, out, err
	}
	for _, e := range list {
		out.Entries = append(out.Entries, entryView(e))
	}
	out.CanChange = s.opts.WatchWrite
	if out.LastEventID, err = store.LastWatchEvent(ctx); err != nil {
		return nil, out, err
	}
	lease, err := store.ReadLease(ctx, daemon.LeaseName)
	if err != nil {
		return nil, out, err
	}
	if lease != nil && !lease.Expired(s.opts.Now()) {
		out.Runner.Running, out.Runner.Owner = true, lease.Owner
	}
	runs, err := daemon.Collectors(ctx, store)
	if err != nil {
		return nil, out, err
	}
	if c, ok := runs["watch"]; ok {
		out.Runner.LastPass, out.Runner.LastOK, out.Runner.NewEvents, out.Runner.Errors = c.At.UTC().Format(time.RFC3339), c.OK, c.Added, c.Errors
	}
	h, err := watch.Check(ctx, store, s.opts.Now())
	if err != nil {
		return nil, out, err
	}
	if out.Runner.Blind, out.Runner.Warning = h.Blind, h.Warning; h.Blind {
		out.Runner.SeenSince = h.Since.Format(time.RFC3339)
	}
	if !out.Runner.Running {
		out.Note = "no daemon runs the passes: events appear only when the user runs okx-mcp watch once, watch serve or daemon run"
	}
	return nil, out, nil
}

func (s *service) getWatchEvents(ctx context.Context, _ *mcp.CallToolRequest, in watchEventsInput) (*mcp.CallToolResult, WatchEventsResult, error) {
	out := WatchEventsResult{Events: []WatchEvent{}}
	limit := in.Limit
	switch {
	case limit == 0:
		limit = 100
	case limit < 1 || limit > 500:
		return nil, out, errors.New("limit must be between 1 and 500")
	}
	severity := strings.ToLower(strings.TrimSpace(in.Severity))
	if severity != "" && severity != watch.Info && severity != watch.Action {
		return nil, out, errors.New("severity must be info or action")
	}
	if in.After < 0 {
		return nil, out, errors.New("after must be 0 or an event ID")
	}
	from, _, err := journalWindow(in.Since, "")
	if err != nil {
		return nil, out, err
	}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, out, err
	}
	list, err := store.WatchEvents(ctx, datastore.WatchFilter{After: in.After, Since: from, Severity: severity,
		Instrument: strings.ToUpper(strings.TrimSpace(in.Instrument)), Kind: strings.TrimSpace(in.Kind), Unacked: in.Unacked, Limit: limit + 1})
	if err != nil {
		return nil, out, err
	}
	if len(list) > limit {
		list, out.More = list[:limit], true
	}
	out.NextAfter = in.After
	for _, e := range list {
		data := map[string]any{}
		_ = json.Unmarshal([]byte(e.Data), &data)
		out.Events = append(out.Events, WatchEvent{ID: e.ID, Time: stamp(e.TsMS), Entry: e.Entry, Instrument: e.Instrument, Detector: e.Detector,
			Kind: e.Kind, Severity: e.Severity, Message: e.Message, Key: e.Key, Data: data, Acked: stamp(e.AckedMS), AckOrigin: e.AckOrigin, AckNote: e.AckNote})
		out.NextAfter = e.ID
	}
	if out.LastEventID, err = store.LastWatchEvent(ctx); err != nil {
		return nil, out, err
	}
	h, err := watch.Check(ctx, store, s.opts.Now())
	out.Warning = h.Warning
	return nil, out, err
}

func registerWatchTools(server *mcp.Server, s *service, annotations func(string) *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "watch_list",
		Description: "The local watch list: each watched pair with its detectors, source, note, expiry, last pass and last error, " +
			"whether a daemon runs the passes, and the newest event ID. The user changes the list in the terminal (okx-mcp watch add, " +
			"remove, pause). No key is needed and nothing on OKX is read or changed.",
		Annotations: annotations("Watch list"),
	}, s.watchList)
	mcp.AddTool(server, &mcp.Tool{
		Name: "get_watch_events",
		Description: "Events recorded by the watch passes, oldest first after a cursor: big moves, RSI dips and spikes, volume spikes, " +
			"price crossings, daily closes past a level, regime flips, risk news, open journal orders whose price was touched, and " +
			"active ranges. An action event asks the agent to look now (an order-touch means the order may have filled: check it with " +
			"get_order). A watch-blind event or a warning means that the watch no longer sees the market: tell the user, and check open orders and " +
			"stops with get_open_orders. Events never place or change orders. Keep next_after as the cursor for the next call.",
		Annotations: annotations("Watch events"),
	}, s.getWatchEvents)
}
