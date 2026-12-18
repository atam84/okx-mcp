package orderbook

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

const (
	publicURL  = "wss://ws.okx.com/ws/v5/public"
	demoURL    = "wss://wspap.okx.com/ws/v5/public"
	maxMessage = 1 << 20
)

type Stream struct {
	Instrument string
	Demo       bool
	Depth      int
	// Updates is the requested number of increments after a snapshot.
	// A negative value streams until cancellation.
	Updates int
	Record  io.Writer
	// OnReconnect lets continuous consumers mark the previous book unusable.
	OnReconnect func(error)
}

type consumer struct {
	Stream
	book      book
	emit      func(View) error
	records   *json.Encoder
	snapshots int
}

func (s Stream) consumer(emit func(View) error) (*consumer, error) {
	id, err := NormalizePair(s.Instrument)
	if err != nil {
		return nil, err
	}
	if s.Depth < 1 || s.Depth > MaxDepth {
		return nil, fmt.Errorf("depth must be between 1 and %d", MaxDepth)
	}
	s.Instrument = id
	c := &consumer{Stream: s, emit: emit}
	if s.Record != nil {
		c.records = json.NewEncoder(s.Record)
	}
	return c, nil
}

type terminalError struct{ error }

// process is shared by the live connection and offline replay.
func (c *consumer) process(r record) (bool, error) {
	if r.Demo != c.Demo || r.ReceivedAt.IsZero() {
		return false, errors.New("invalid recording time or environment")
	}
	var m message
	if err := json.Unmarshal(r.Message, &m); err != nil {
		return false, fmt.Errorf("decode books message: %w", err)
	}
	if m.Event == "error" {
		return false, terminalError{fmt.Errorf("OKX rejected books subscription (code %.12q)", m.Code)}
	}
	if m.Arg != (subscription{"books", c.Instrument}) {
		return false, errors.New("unexpected channel or instrument")
	}
	if m.Event == "subscribe" {
		return false, nil
	}
	if err := c.book.apply(m, r.ReceivedAt, c.Depth); err != nil {
		return false, err
	}
	if m.Action == "snapshot" {
		c.snapshots++
	}
	v := c.book.view
	v.Instrument, v.Demo, v.Resyncs = c.Instrument, c.Demo, c.snapshots-1
	if c.records != nil {
		if err := c.records.Encode(r); err != nil {
			return false, terminalError{err}
		}
	}
	if err := c.emit(v); err != nil {
		return false, terminalError{err}
	}
	return c.Updates >= 0 && v.Updates >= c.Updates, nil
}

// Replay reads only the supplied stream. An invalid event terminates replay
// rather than silently skipping a gap or opening a live connection.
func (s Stream) Replay(ctx context.Context, src io.Reader, emit func(View) error) error {
	c, err := s.consumer(emit)
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(src)
	scanner.Buffer(nil, 2*maxMessage)
	for line := 1; scanner.Scan(); line++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		var r record
		if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
			return fmt.Errorf("record %d: %w", line, err)
		}
		done, err := c.process(r)
		if err != nil {
			return fmt.Errorf("record %d: %w", line, err)
		}
		if done {
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if c.snapshots == 0 || c.Updates >= 0 {
		return errors.New("recording ended before the requested book was available")
	}
	return nil
}

// Watch has no authentication or configurable network destination. The only
// outbound data are the public subscription and a keepalive on idle feeds.
func (s Stream) Watch(ctx context.Context, emit func(View) error) error {
	url := publicURL
	if s.Demo {
		url = demoURL
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return s.watch(ctx, emit, url, client, 500*time.Millisecond)
}

func (s Stream) watch(ctx context.Context, emit func(View) error, url string, client *http.Client, backoff time.Duration) error {
	c, err := s.consumer(emit)
	if err != nil {
		return err
	}
	for failures := 0; ; failures++ {
		// A fresh connection always requires its own snapshot.
		c.book = book{}
		start := time.Now()
		err = c.session(ctx, url, client)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var stop terminalError
		if errors.As(err, &stop) {
			return stop.error
		}
		if time.Since(start) > time.Minute {
			failures = 0
		}
		if failures >= 3 {
			return fmt.Errorf("books stream unavailable after reconnects: %w", err)
		}
		if s.OnReconnect != nil {
			s.OnReconnect(err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff << failures):
		}
	}
}

func (c *consumer) session(ctx context.Context, url string, client *http.Client) error {
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: client})
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxMessage)
	sub, _ := json.Marshal(struct {
		Op   string         `json:"op"`
		Args []subscription `json:"args"`
	}{"subscribe", []subscription{{"books", c.Instrument}}})
	writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = conn.Write(writeCtx, websocket.MessageText, sub)
	cancel()
	if err != nil {
		return err
	}
	for {
		readCtx, stop := context.WithTimeout(ctx, 25*time.Second)
		ping := time.AfterFunc(15*time.Second, func() {
			// A simultaneous read must not cancel an in-flight ping write.
			pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_ = conn.Write(pingCtx, websocket.MessageText, []byte("ping"))
		})
		kind, raw, err := conn.Read(readCtx)
		ping.Stop()
		stop()
		if err != nil {
			return err
		}
		if kind != websocket.MessageText {
			return errors.New("expected a books text message")
		}
		if string(raw) == "pong" {
			continue
		}
		done, err := c.process(record{ReceivedAt: time.Now().UTC(), Demo: c.Demo, Message: raw})
		if err != nil || done {
			return err
		}
	}
}
