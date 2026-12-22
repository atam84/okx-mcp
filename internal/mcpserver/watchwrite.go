package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"okx-mcp/internal/datastore"
	"okx-mcp/internal/pluginmanager"
	"okx-mcp/internal/watch"
)

// An agent's entry always expires: 7 days unless it says otherwise.
const defaultAgentTTL = 7 * 24 * time.Hour

type watchAddInput struct {
	Instrument   string                    `json:"instrument" jsonschema:"a Spot USDT pair such as SOL-USDT, or * for every pair with an open order in the journal (order-touch only)"`
	Detectors    []string                  `json:"detectors" jsonschema:"1 to 10 detectors, NAME[:ARG...][@info|@action]: price-cross:PRICE:up|down, big-move[:PCT_1H:PCT_4H], rsi[:LOW:DROP_24H:HIGH:RISE_24H], volume-spike[:RATIO:PCT_1H], daily-close-level:PRICE:below|above:1d|1d_okx, regime:SMA_DAYS:1d|1d_okx, news-risk, order-touch, range-swing:STEP_PCT:MIN_PER_DAY[:HOURS]; or plugin:ID[@info|@action] for an approved detector plugin, at most 3"`
	PluginParams map[string]map[string]any `json:"plugin_params,omitempty" jsonschema:"parameters of the plugin detectors, by plugin ID, each checked against the plugin's input schema (watch.params)"`
	ID           string                    `json:"id,omitempty" jsonschema:"entry ID, default the instrument (orders for *); another ID adds a second entry on the same pair"`
	TTL          string                    `json:"ttl,omitempty" jsonschema:"lifetime such as 7d or 12h, default 7d, at most 365d; an entry added here always expires"`
	Note         string                    `json:"note,omitempty" jsonschema:"why the pair is watched, at most 200 characters"`
	Tags         []string                  `json:"tags,omitempty" jsonschema:"up to 5 order tags or strategies the entry follows, such as T-ARB-4"`
	Held         bool                      `json:"held,omitempty" jsonschema:"the user holds the pair: rises and spikes become action events"`
	Replace      bool                      `json:"replace,omitempty" jsonschema:"replace the entry with the same ID, whoever added it; a detector left unchanged keeps its state, and a plugin whose parameters change starts over"`
}

// WatchAddResult answers watch_add.
type WatchAddResult struct {
	Entry    WatchEntry `json:"entry"`
	Replaced bool       `json:"replaced"`
}

type watchIDInput struct {
	ID string `json:"id" jsonschema:"the entry ID, as watch_list shows it"`
}

// WatchRemoveResult answers watch_remove.
type WatchRemoveResult struct {
	Removed WatchEntry `json:"removed"`
}

type watchPauseInput struct {
	ID     string `json:"id" jsonschema:"the entry ID, as watch_list shows it"`
	Paused *bool  `json:"paused,omitempty" jsonschema:"true (default) pauses the entry, false resumes it"`
}

// WatchPauseResult answers watch_pause.
type WatchPauseResult struct {
	Entry WatchEntry `json:"entry"`
}

type ackInput struct {
	IDs  []int64 `json:"ids" jsonschema:"1 to 100 event IDs from get_watch_events"`
	Note string  `json:"note,omitempty" jsonschema:"what was done about the events, at most 200 characters"`
}

// AckResult answers ack_watch_event.
type AckResult struct {
	Acknowledged []int64 `json:"acknowledged"`
	Skipped      []int64 `json:"skipped" jsonschema:"unknown, pruned or already acknowledged events, left as they were"`
}

func cleanNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > 200 || strings.ContainsFunc(note, func(r rune) bool { return r < 0x20 }) {
		return "", errors.New("note: at most 200 characters, no control characters")
	}
	return note, nil
}

func (s *service) watchAdd(ctx context.Context, _ *mcp.CallToolRequest, in watchAddInput) (*mcp.CallToolResult, WatchAddResult, error) {
	var out WatchAddResult
	ttl := defaultAgentTTL
	if strings.TrimSpace(in.TTL) != "" {
		var err error
		if ttl, err = watch.ParseTTL(in.TTL); err != nil {
			return nil, out, errors.New("ttl: use 7d or 12h")
		}
		if ttl == 0 {
			return nil, out, errors.New("ttl: an entry added through MCP must expire, at most 365d")
		}
	}
	note, err := cleanNote(in.Note)
	if err != nil {
		return nil, out, err
	}
	e, err := watch.NewEntry(strings.TrimSpace(in.ID), in.Instrument, in.Detectors, "agent", note, in.Held, ttl, s.opts.Now())
	if err == nil {
		err = e.SetTags(in.Tags)
	}
	if err == nil && len(in.PluginParams) > 0 {
		raw := map[string]json.RawMessage{}
		for id, obj := range in.PluginParams {
			if raw[id], err = json.Marshal(obj); err != nil {
				break
			}
		}
		if err == nil {
			err = e.SetParams(raw)
		}
	}
	if err == nil {
		err = checkPlugins(s.opts.Plugins, e)
	}
	if err != nil {
		return nil, out, err
	}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, out, err
	}
	if out.Replaced, err = watch.Add(ctx, store, e, in.Replace, datastore.OriginMCP); err != nil {
		if errors.Is(err, datastore.ErrWatchExists) || strings.Contains(err.Error(), "exists") {
			return nil, out, fmt.Errorf("entry %s exists: set replace, or pick another id", e.ID)
		}
		return nil, out, err
	}
	out.Entry = entryView(e)
	return nil, out, nil
}

// checkPlugins refuses an entry whose plugin detectors cannot run: each
// must be approved, declare the watch-detector capability and accept its
// parameters.
func checkPlugins(m pluginmanager.Manager, e watch.Entry) error {
	params := e.PluginParams()
	for _, id := range e.Plugins() {
		if err := m.CheckDetector(id, params[id]); err != nil {
			return err
		}
	}
	return nil
}

func (s *service) storedEntry(ctx context.Context, store *datastore.Store, id string) (watch.Entry, error) {
	w, ok, err := store.WatchEntryByID(ctx, strings.TrimSpace(id))
	if err != nil {
		return watch.Entry{}, err
	}
	if !ok {
		return watch.Entry{}, fmt.Errorf("no watch entry %q: see watch_list", id)
	}
	e, _ := watch.Parse(w)
	return e, nil
}

func (s *service) watchRemove(ctx context.Context, _ *mcp.CallToolRequest, in watchIDInput) (*mcp.CallToolResult, WatchRemoveResult, error) {
	var out WatchRemoveResult
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, out, err
	}
	e, err := s.storedEntry(ctx, store, in.ID)
	if err != nil {
		return nil, out, err
	}
	ok, err := store.RemoveWatchEntry(ctx, e.ID, datastore.OriginMCP, s.opts.Now())
	if err != nil {
		return nil, out, err
	}
	if !ok {
		return nil, out, fmt.Errorf("no watch entry %q: see watch_list", in.ID)
	}
	out.Removed = entryView(e)
	return nil, out, nil
}

func (s *service) watchPause(ctx context.Context, _ *mcp.CallToolRequest, in watchPauseInput) (*mcp.CallToolResult, WatchPauseResult, error) {
	var out WatchPauseResult
	paused := in.Paused == nil || *in.Paused
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, out, err
	}
	e, err := s.storedEntry(ctx, store, in.ID)
	if err != nil {
		return nil, out, err
	}
	if _, err := store.PauseWatchEntry(ctx, e.ID, paused, datastore.OriginMCP, s.opts.Now()); err != nil {
		return nil, out, err
	}
	e.Paused = paused
	out.Entry = entryView(e)
	return nil, out, nil
}

func (s *service) ackWatchEvent(ctx context.Context, _ *mcp.CallToolRequest, in ackInput) (*mcp.CallToolResult, AckResult, error) {
	out := AckResult{Acknowledged: []int64{}, Skipped: []int64{}}
	var ids []int64
	for _, id := range in.IDs {
		if id < 1 {
			return nil, out, errors.New("ids are positive event IDs")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > 100 {
		return nil, out, errors.New("give 1 to 100 event IDs")
	}
	note, err := cleanNote(in.Note)
	if err != nil {
		return nil, out, err
	}
	store, err := s.dataStore(ctx)
	if err != nil {
		return nil, out, err
	}
	done, err := store.AckWatchEvents(ctx, ids, note, datastore.OriginMCP, s.opts.Now())
	if err != nil {
		return nil, out, err
	}
	out.Acknowledged = done
	for _, id := range ids {
		if !slices.Contains(done, id) {
			out.Skipped = append(out.Skipped, id)
		}
	}
	return nil, out, nil
}

// registerWatchWriteTools adds the tools that change the local watch list.
// They never read or change the OKX account, but they change what wakes
// the agent, so they exist only with -enable-watch-write and every change
// is logged for okx-mcp watch changes.
func registerWatchWriteTools(server *mcp.Server, s *service) {
	closedWorld := false
	yes := true
	no := false
	write := func(title string, destructive, idempotent bool) *mcp.ToolAnnotations {
		d := &no
		if destructive {
			d = &yes
		}
		return &mcp.ToolAnnotations{Title: title, DestructiveHint: d, IdempotentHint: idempotent, OpenWorldHint: &closedWorld}
	}
	mcp.AddTool(server, &mcp.Tool{
		Name: "watch_add",
		Description: "Add a pair to the local watch list with its detectors, as an agent entry that expires (default 7 days). " +
			"Use it when the user asks, or when the user's own rules call for it (a level to watch after an order, for example), " +
			"and tell the user what you added. It never reads or changes the OKX account. Every change is logged for the user " +
			"(okx-mcp watch changes).",
		Annotations: write("Add to the watch list", true, false),
	}, s.watchAdd)
	mcp.AddTool(server, &mcp.Tool{
		Name: "watch_remove",
		Description: "Remove an entry from the local watch list, whoever added it. Tell the user what you removed. " +
			"Never touches the OKX account; the change is logged.",
		Annotations: write("Remove from the watch list", true, true),
	}, s.watchRemove)
	mcp.AddTool(server, &mcp.Tool{
		Name:        "watch_pause",
		Description: "Pause (or resume with paused false) a watch-list entry: a paused entry is skipped by the passes. Never touches the OKX account; the change is logged.",
		Annotations: write("Pause a watch entry", false, true),
	}, s.watchPause)
	mcp.AddTool(server, &mcp.Tool{
		Name: "ack_watch_event",
		Description: "Mark watch events as handled, with a short note on what was done, so get_watch_events with unacked " +
			"shows only what is left. An event keeps its first acknowledgment. Never touches the OKX account; the change is logged.",
		Annotations: write("Acknowledge watch events", false, true),
	}, s.ackWatchEvent)
}
