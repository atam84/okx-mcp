package okx

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// muteLink forwards TCP connections to a server. mute makes the open ones go
// silent both ways, as when the machine's address changes: nothing is closed
// and nothing arrives. Later connections work.
type muteLink struct {
	target string
	mu     sync.Mutex
	open   []*atomic.Bool
	dials  atomic.Int32
}

func (l *muteLink) mute() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, m := range l.open {
		m.Store(true)
	}
}

func (l *muteLink) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	server, err := (&net.Dialer{}).DialContext(ctx, "tcp", l.target)
	if err != nil {
		return nil, err
	}
	l.dials.Add(1)
	muted := &atomic.Bool{}
	l.mu.Lock()
	l.open = append(l.open, muted)
	l.mu.Unlock()
	client, inner := net.Pipe()
	forward := func(to io.WriteCloser, from io.Reader) {
		defer to.Close()
		buf := make([]byte, 32<<10)
		for {
			n, err := from.Read(buf)
			if n > 0 && !muted.Load() {
				if _, err := to.Write(buf[:n]); err != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	go forward(server, inner)
	go forward(inner, server)
	return client, nil
}

// A connection that dies without a word is left within the ping delays, and
// the next request opens another. The request that was on it fails: it is
// never sent again by itself, since an order may have been executed.
func TestDeadConnectionIsReplaced(t *testing.T) {
	var received sync.Map
	count := func(path string) int32 {
		v, _ := received.LoadOrStore(path, &atomic.Int32{})
		return v.(*atomic.Int32).Load()
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, _ := received.LoadOrStore(r.URL.Path, &atomic.Int32{})
		v.(*atomic.Int32).Add(1)
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
		}
		_, _ = io.WriteString(w, r.Proto)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	link := &muteLink{target: server.Listener.Addr().String()}
	transport := newTransport(150*time.Millisecond, 100*time.Millisecond)
	transport.DialContext = link.dial
	transport.TLSClientConfig = &tls.Config{RootCAs: server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, ServerName: "example.com"}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	send := func(method, path string) (string, error) {
		req, err := http.NewRequestWithContext(t.Context(), method, "https://example.com"+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}
	if got, err := send(http.MethodGet, "/first"); err != nil || got != "HTTP/2.0" {
		t.Fatalf("%q %v", got, err)
	}

	// An order reaches the server, then the link goes silent.
	failed := make(chan error, 1)
	started := time.Now()
	go func() {
		_, err := send(http.MethodPost, "/slow")
		failed <- err
	}()
	for count("/slow") == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	link.mute()
	if err := <-failed; err == nil || time.Since(started) > 3*time.Second {
		t.Fatalf("the dead connection was kept %s: %v", time.Since(started), err)
	}
	if got, err := send(http.MethodGet, "/after"); err != nil || got != "HTTP/2.0" {
		t.Fatalf("no new connection: %q %v", got, err)
	}
	if count("/slow") != 1 || link.dials.Load() != 2 {
		t.Fatalf("the order was sent %d times over %d connections", count("/slow"), link.dials.Load())
	}

	// The same while nothing is being sent.
	link.mute()
	time.Sleep(600 * time.Millisecond)
	if _, err := send(http.MethodPost, "/idle"); err != nil || count("/idle") != 1 {
		t.Fatalf("idle: %v, received %d times", err, count("/idle"))
	}
}
