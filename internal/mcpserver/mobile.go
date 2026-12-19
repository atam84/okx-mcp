package mcpserver

import (
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MobileHandler builds a separate server. Never inherit the stdio tool
// registry, credentials, filesystem access or trading options.
func MobileHandler(ex Exchange, version, authority, token string) (http.Handler, error) {
	addr, err := netip.ParseAddrPort(authority)
	if err != nil || addr.Port() == 0 || addr.Addr().Zone() != "" || !addr.Addr().IsPrivate() && !addr.Addr().IsLoopback() || authority != addr.String() {
		return nil, fmt.Errorf("mobile requires an explicit private or loopback IP and port")
	}
	if _, err := hex.DecodeString(token); err != nil || len(token) != 64 || strings.Count(token, token[:1]) == 64 {
		return nil, fmt.Errorf("expected a random 32-byte token encoded as hex")
	}
	s := &service{ex: ex, opts: Options{Now: time.Now, pageDelay: 220 * time.Millisecond}, instruments: map[string]*instrumentSet{}, prices: map[string]*priceSet{}}
	server := mcp.NewServer(&mcp.Implementation{Name: "okx-public", Version: version}, &mcp.ServerOptions{Instructions: "Public OKX market observations only. No account access or trading."})
	read := func(name, description string) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true}}
	}
	mcp.AddTool(server, read("get_asset_price", "Public Spot conversion to USDT."), s.getAssetPrice)
	mcp.AddTool(server, read("get_instrument", "Public instrument rules and ticker."), s.getInstrument)
	mcp.AddTool(server, read("get_open_interest", "Public open interest for futures and swaps."), s.getOpenInterest)
	mcp.AddTool(server, read("get_funding_rate", "Public funding history and forecast."), s.getFundingRate)
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	slots := make(chan struct{}, 4)
	expected := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.TLS == nil || r.Host != authority || len(r.Header.Values("Origin")) > 0 || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.RequestURI() != "/mcp" {
			http.NotFound(w, r)
			return
		}
		auth := r.Header.Values("Authorization")
		if len(auth) != 1 || subtle.ConstantTimeCompare([]byte(auth[0]), expected) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="okx-public"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		const limit = 64 << 10
		if r.ContentLength > limit {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", http.StatusTooManyRequests)
			return
		}
		transport.ServeHTTP(w, r)
	}), nil
}
