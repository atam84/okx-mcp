package okx

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSignatureKnownVectors(t *testing.T) {
	// The secret and timestamp are the examples from OKX's REST
	// authentication docs; the expected values were computed with
	// `openssl dgst -sha256 -hmac <secret> -binary | base64`.
	const secret = "22582BD0CFF14C41EDBF1AB98506286D"
	cases := map[string]string{
		"2020-12-08T09:08:57.715ZGET/api/v5/account/balance?ccy=BTC":                                                                                  "HiZhvSfMtWJA3uUIVXV3a/bSXNPCWvYFXoGCVS8V4zY=",
		`2020-12-08T09:08:57.715ZPOST/api/v5/trade/order{"instId":"BTC-USDT","tdMode":"cash","side":"buy","ordType":"limit","px":"1000","sz":"0.01"}`: "vqpQPwUQp2xvmq0eLQaV4D6L6WQNFXncJ8rIkcXkDMs=",
	}
	for prehash, want := range cases {
		if got := sign(secret, prehash); got != want {
			t.Errorf("sign(%q) = %s, want %s", prehash, got, want)
		}
	}
}

func TestAllowlistIsExactlyTheReviewedSet(t *testing.T) {
	// Adding an endpoint must be a deliberate, reviewed change to this test.
	want := map[string]endpoint{
		"GET /api/v5/public/funding-rate":                        {},
		"GET /api/v5/public/funding-rate-history":                {},
		"GET /api/v5/rubik/stat/contracts/open-interest-history": {},

		"GET /api/v5/account/leverage-info":        {signed: true},
		"GET /api/v5/account/trade-fee":            {signed: true},
		"POST /api/v5/account/set-leverage":        {signed: true, write: true},
		"GET /api/v5/public/time":                  {},
		"GET /api/v5/public/open-interest":         {},
		"GET /api/v5/public/instruments":           {},
		"GET /api/v5/market/tickers":               {},
		"GET /api/v5/market/ticker":                {},
		"GET /api/v5/market/history-candles":       {},
		"GET /api/v5/account/config":               {signed: true},
		"GET /api/v5/account/balance":              {signed: true},
		"GET /api/v5/account/positions":            {signed: true},
		"GET /api/v5/asset/balances":               {signed: true},
		"GET /api/v5/finance/savings/balance":      {signed: true},
		"GET /api/v5/asset/deposit-history":        {signed: true},
		"GET /api/v5/asset/withdrawal-history":     {signed: true},
		"GET /api/v5/trade/order":                  {signed: true},
		"GET /api/v5/trade/orders-pending":         {signed: true},
		"GET /api/v5/trade/orders-algo-pending":    {signed: true},
		"GET /api/v5/trade/orders-history-archive": {signed: true},
		"GET /api/v5/trade/fills-history":          {signed: true},
		"POST /api/v5/trade/batch-orders":          {signed: true, write: true, expiry: true},
		"POST /api/v5/trade/order":                 {signed: true, write: true, expiry: true},
		"POST /api/v5/trade/amend-order":           {signed: true, write: true, expiry: true},
		"POST /api/v5/trade/cancel-order":          {signed: true, write: true},
		"POST /api/v5/trade/order-algo":            {signed: true, write: true},
		"POST /api/v5/trade/cancel-algos":          {signed: true, write: true},
		"POST /api/v5/trade/close-position":        {signed: true, write: true},
	}
	if !maps.Equal(allowedEndpoints, want) {
		t.Fatalf("allowlist changed: %v", allowedEndpoints)
	}
	for key, ep := range allowedEndpoints {
		method, path, _ := strings.Cut(key, " ")
		// The isolated leverage setting is the sole non-order write.
		if (method == http.MethodPost) != ep.write || (ep.write && (!ep.signed || (!strings.HasPrefix(path, "/api/v5/trade/") && path != leveragePath))) {
			t.Errorf("%s: write=%v", key, ep.write)
		}
		// The only withdrawal path is the read-only history (PL-10).
		if (strings.Contains(path, "withdraw") && key != "GET /api/v5/asset/withdrawal-history") || strings.Contains(path, "transfer") {
			t.Errorf("%s moves funds", key)
		}
	}
}

func TestUnlistedEndpointIsNeverSent(t *testing.T) {
	var requests int
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	defer server.Close()
	c := newClient(server.URL, server.Client(), Options{Auth: testAuth, Trading: true})
	for _, req := range [][2]string{
		{http.MethodPost, "/api/v5/asset/withdrawal"}, {http.MethodPost, "/api/v5/asset/transfer"},
		{http.MethodPost, "/api/v5/account/set-position-mode"}, {http.MethodPost, "/api/v5/trade/amend-batch-orders"},
		{http.MethodPost, "/api/v5/finance/savings/purchase-redempt"}, {http.MethodDelete, "/api/v5/trade/order"},
		{http.MethodGet, "/api/v5/trade/cancel-order"},
	} {
		var out any
		if err := c.call(context.Background(), req[0], req[1], nil, nil, &out); err == nil {
			t.Errorf("%s %s was allowed", req[0], req[1])
		}
	}
	if requests != 0 {
		t.Fatalf("%d requests reached the server", requests)
	}
}

func TestWriteEndpointsNeedTradingEnabled(t *testing.T) {
	var requests int
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	defer server.Close()
	c := newClient(server.URL, server.Client(), Options{Auth: testAuth})
	ctx := context.Background()
	calls := map[string]func() error{
		"place":  func() error { _, err := c.PlaceOrder(ctx, OrderRequest{InstID: "BTC-USDT"}); return err },
		"amend":  func() error { _, err := c.AmendOrder(ctx, AmendRequest{InstID: "BTC-USDT"}); return err },
		"cancel": func() error { _, err := c.CancelOrder(ctx, CancelRequest{InstID: "BTC-USDT"}); return err },
		"algo":   func() error { _, err := c.PlaceAlgoOrder(ctx, AlgoOrderRequest{InstID: "BTC-USDT"}); return err },
		"cancel algo": func() error {
			_, err := c.CancelAlgoOrder(ctx, CancelAlgoRequest{InstID: "BTC-USDT", AlgoID: "1"})
			return err
		},
		"close": func() error {
			_, err := c.ClosePosition(ctx, ClosePositionRequest{InstID: "BTC-USDT-SWAP", MgnMode: "cross"})
			return err
		},
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, ErrTradingDisabled) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if requests != 0 {
		t.Fatalf("%d requests reached the server", requests)
	}
}

var testAuth = &Auth{APIKey: "37c541a1-0000-4c2b-8f8a-10fe7a038418", Secret: "testsecret", Passphrase: "Pass-phrase1"}

// mockOKX checks every signed request independently of the client code and
// answers with handle, or a default response per path.
type mockOKX struct {
	t       *testing.T
	mu      sync.Mutex
	calls   []string
	headers []http.Header
	bodies  []string
	handle  func(w http.ResponseWriter, r *http.Request, body string) bool
}

func (m *mockOKX) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data, _ := io.ReadAll(r.Body)
	body := string(data)
	m.mu.Lock()
	m.calls = append(m.calls, r.Method+" "+r.URL.Path)
	m.headers = append(m.headers, r.Header.Clone())
	m.bodies = append(m.bodies, body)
	m.mu.Unlock()
	if ts := r.Header.Get("OK-ACCESS-TIMESTAMP"); ts != "" {
		if _, err := time.Parse(timestampLayout, ts); err != nil || !strings.HasSuffix(ts, "Z") || len(ts) != 24 {
			m.t.Errorf("%s: timestamp %q is not ISO 8601 UTC with milliseconds", r.URL.Path, ts)
		}
		requestPath := r.URL.Path
		if r.URL.RawQuery != "" {
			requestPath += "?" + r.URL.RawQuery
		}
		mac := hmac.New(sha256.New, []byte(testAuth.Secret))
		mac.Write([]byte(ts + r.Method + requestPath + body))
		if r.Header.Get("OK-ACCESS-SIGN") != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
			m.t.Errorf("%s: bad signature", r.URL.Path)
			_, _ = fmt.Fprint(w, `{"code":"50113","msg":"Invalid Sign","data":[]}`)
			return
		}
		if r.Header.Get("OK-ACCESS-KEY") != testAuth.APIKey || r.Header.Get("OK-ACCESS-PASSPHRASE") != testAuth.Passphrase {
			m.t.Errorf("%s: key or passphrase header missing", r.URL.Path)
		}
	}
	if m.handle != nil && m.handle(w, r, body) {
		return
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v5/public/time":
		_, _ = fmt.Fprintf(w, `{"code":"0","msg":"","data":[{"ts":"%d"}]}`, time.Now().UnixMilli()+5000)
	case "GET /api/v5/account/config":
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"uid":"1","acctLv":"2","posMode":"net_mode","perm":"read_only","ip":"1.2.3.4","label":"mcp"}]}`)
	case "GET /api/v5/account/balance":
		if r.URL.RawQuery != "" {
			m.t.Errorf("balance query %q", r.URL.RawQuery)
		}
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"totalEq":"100","details":[{"ccy":"BTC","eq":"0.001","availBal":"0.001","frozenBal":"0"}]}]}`)
	case "GET /api/v5/trade/fills-history":
		q := r.URL.Query()
		if q.Get("instType") != "SPOT" || q.Get("instId") != "BTC-USDT" || q.Get("begin") != "1761868800000" || q.Get("after") != "99" || q.Get("limit") != "100" {
			m.t.Errorf("fills query %s", r.URL.RawQuery)
		}
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"instType":"SPOT","instId":"BTC-USDT","tradeId":"1","ordId":"2","billId":"98",
			"side":"buy","fillPx":"90000","fillSz":"0.01","fee":"-0.00001","feeCcy":"BTC","execType":"T","ts":"1761900000000"}]}`)
	case "GET /api/v5/trade/orders-algo-pending":
		if r.URL.RawQuery != "limit=100&ordType=conditional,oco" {
			m.t.Errorf("algo query %q", r.URL.RawQuery)
		}
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"algoId":"7","instId":"BTC-USDT-SWAP","ordType":"oco","slTriggerPx":"90000","closeFraction":"1"}]}`)
	case "POST /api/v5/trade/order":
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"ordId":"312269865356374016","clOrdId":"mcp1","sCode":"0","sMsg":"Order placed","ts":"1"}]}`)
	case "POST /api/v5/trade/cancel-algos":
		_, _ = fmt.Fprint(w, `{"code":"0","msg":"","data":[{"algoId":"7","sCode":"0","sMsg":""}]}`)
	default:
		m.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func (m *mockOKX) count(call string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, c := range m.calls {
		if c == call {
			n++
		}
	}
	return n
}

func newMock(t *testing.T, opts Options) (*mockOKX, *Client) {
	t.Helper()
	m := &mockOKX{t: t}
	server := httptest.NewTLSServer(m)
	t.Cleanup(server.Close)
	if opts.Auth == nil {
		opts.Auth = testAuth
	}
	return m, newClient(server.URL, server.Client(), opts)
}

func TestSignedReadRequest(t *testing.T) {
	m, c := newMock(t, Options{})
	b, err := c.Balance(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if string(b.TotalEq) != "100" || len(b.Details) != 1 || string(b.Details[0].AvailBal) != "0.001" {
		t.Fatalf("balance %+v", b)
	}
	// The server clock is synced once before the first signed request.
	if m.count("GET /api/v5/public/time") != 1 {
		t.Fatalf("calls %v", m.calls)
	}
	for _, h := range m.headers {
		if h.Get("x-simulated-trading") != "" {
			t.Fatal("demo header sent on a live client")
		}
	}

	algo, err := c.PendingAlgoOrders(context.Background(), "conditional,oco", "")
	if err != nil || len(algo) != 1 || algo[0].CloseFraction != "1" {
		t.Fatalf("algo orders %+v %v", algo, err)
	}

	fills, err := c.Fills(context.Background(), FillQuery{InstType: InstSpot, InstID: "BTC-USDT",
		Begin: time.UnixMilli(1761868800000), After: "99"})
	if err != nil || len(fills) != 1 || string(fills[0].Fee) != "-0.00001" || fills[0].BillID != "98" {
		t.Fatalf("fills %+v %v", fills, err)
	}
}

func TestDemoHeaderAndOrderExpiry(t *testing.T) {
	m, c := newMock(t, Options{Demo: true, Trading: true})
	ack, err := c.PlaceOrder(context.Background(), OrderRequest{InstID: "BTC-USDT", TdMode: "cash", Side: "buy",
		OrdType: "limit", Px: "1000", Sz: "0.01", ClOrdID: "mcp1"})
	if err != nil || ack.OrdID != "312269865356374016" {
		t.Fatalf("ack %+v %v", ack, err)
	}
	if _, err := c.CancelAlgoOrder(context.Background(), CancelAlgoRequest{InstID: "BTC-USDT-SWAP", AlgoID: "7"}); err != nil {
		t.Fatal(err)
	}
	for i, call := range m.calls {
		if m.headers[i].Get("x-simulated-trading") != "1" {
			t.Errorf("%s: demo header missing", call)
		}
		expiry := m.headers[i].Get("expTime")
		if (call == "POST /api/v5/trade/order") != (expiry != "") {
			t.Errorf("%s: expTime %q", call, expiry)
		}
		switch call {
		case "POST /api/v5/trade/order":
			if m.bodies[i] != `{"instId":"BTC-USDT","tdMode":"cash","clOrdId":"mcp1","side":"buy","ordType":"limit","sz":"0.01","px":"1000"}` {
				t.Errorf("order body %s", m.bodies[i])
			}
			if m.headers[i].Get("Content-Type") != "application/json" {
				t.Error("order sent without a JSON content type")
			}
		case "POST /api/v5/trade/cancel-algos":
			// OKX takes a list of algo orders to cancel.
			if m.bodies[i] != `[{"instId":"BTC-USDT-SWAP","algoId":"7"}]` {
				t.Errorf("cancel-algos body %s", m.bodies[i])
			}
		}
	}
}

func TestClockResyncOnExpiredTimestamp(t *testing.T) {
	m, c := newMock(t, Options{})
	failed := false
	m.handle = func(w http.ResponseWriter, r *http.Request, _ string) bool {
		if r.URL.Path == "/api/v5/account/config" && !failed {
			failed = true
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"code":"50102","msg":"Timestamp request expired","data":[]}`)
			return true
		}
		return false
	}
	cfg, err := c.AccountConfig(context.Background())
	if err != nil || cfg.Perm != "read_only" {
		t.Fatalf("config %+v %v", cfg, err)
	}
	if m.count("GET /api/v5/public/time") != 2 || m.count("GET /api/v5/account/config") != 2 {
		t.Fatalf("expected one resync and one retry: %v", m.calls)
	}
}

func TestRateLimitPausesAllRequests(t *testing.T) {
	for name, respond := range map[string]func(http.ResponseWriter){
		"http 429": func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
		},
		"code 50011": func(w http.ResponseWriter) {
			_, _ = fmt.Fprint(w, `{"code":"50011","msg":"Rate limit reached","data":[]}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, c := newMock(t, Options{})
			now := time.Now()
			c.now = func() time.Time { return now }
			m.handle = func(w http.ResponseWriter, r *http.Request, _ string) bool {
				if r.URL.Path == "/api/v5/account/config" {
					respond(w)
					return true
				}
				return false
			}
			_, err := c.AccountConfig(context.Background())
			var rl *RateLimitError
			if !errors.As(err, &rl) || !rl.Until.After(now) || OutcomeUnknown(err) {
				t.Fatalf("expected a rate limit, got %v", err)
			}
			before := len(m.calls)
			if _, err := c.Balance(context.Background()); !errors.As(err, &rl) {
				t.Fatalf("paused client sent a request: %v", err)
			}
			if len(m.calls) != before {
				t.Fatal("request reached OKX while paused")
			}
			now = now.Add(5 * time.Second)
			if _, err := c.Balance(context.Background()); err != nil {
				t.Fatalf("still paused after the wait: %v", err)
			}
		})
	}
}

func TestErrorMessages(t *testing.T) {
	m, c := newMock(t, Options{Trading: true})
	m.handle = func(w http.ResponseWriter, r *http.Request, _ string) bool {
		switch r.URL.Path {
		case "/api/v5/account/config":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprint(w, `{"code":"50110","msg":"Your IP 203.0.113.9 is not included in your API key's IP whitelist.","data":[]}`)
		case "/api/v5/trade/order":
			_, _ = fmt.Fprint(w, `{"code":"1","msg":"All operations failed","data":[{"ordId":"","clOrdId":"mcp1","sCode":"51008",
				"sMsg":"Order failed. Insufficient USDT balance in account.\u0007"}]}`)
		default:
			return false
		}
		return true
	}
	_, err := c.AccountConfig(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.IsCredentialError() || strings.Contains(err.Error(), "203.0.113.9") ||
		!strings.Contains(err.Error(), "50110") || !strings.Contains(err.Error(), "allowlist") {
		t.Fatalf("auth error not redacted: %v", err)
	}
	_, err = c.PlaceOrder(context.Background(), OrderRequest{InstID: "BTC-USDT"})
	if !errors.As(err, &apiErr) || apiErr.SCode != "51008" || OutcomeUnknown(err) ||
		!strings.Contains(err.Error(), "Insufficient USDT balance") || strings.ContainsRune(err.Error(), '\a') {
		t.Fatalf("order rejection: %v", err)
	}
}

func TestOutcomeUnknown(t *testing.T) {
	if !OutcomeUnknown(&TransportError{Path: "/x", Reason: "timeout"}) || !OutcomeUnknown(&APIError{Code: "50004"}) {
		t.Error("timeouts must be treated as unknown outcomes")
	}
	if OutcomeUnknown(&APIError{Code: "1", SCode: "51008"}) || OutcomeUnknown(&RateLimitError{}) || OutcomeUnknown(ErrTradingDisabled) {
		t.Error("rejections are known outcomes")
	}
	// An acknowledgement OKX never sent leaves the order's fate unknown.
	if _, err := orderAck("/api/v5/trade/order", nil); !OutcomeUnknown(err) {
		t.Errorf("missing acknowledgement: %v", err)
	}
}

func TestTextAcceptsStringsNumbersAndBooleans(t *testing.T) {
	var v struct{ A, B, C, D Text }
	if err := json.Unmarshal([]byte(`{"A":"1.5","B":10459,"C":false,"D":null}`), &v); err != nil {
		t.Fatal(err)
	}
	if v.A != "1.5" || v.B != "10459" || v.C != "false" || v.D != "" {
		t.Fatalf("%+v", v)
	}
	if err := json.Unmarshal([]byte(`{"A":{}}`), &v); err == nil {
		t.Fatal("object accepted as Text")
	}
}

func TestEvaluatePermissions(t *testing.T) {
	cfg := func(perm, ip string) AccountConfig {
		return AccountConfig{Perm: perm, IP: ip, AcctLv: AcctFutures, PosMode: "long_short_mode"}
	}
	cases := []struct {
		name      string
		cfg       AccountConfig
		trading   bool
		accepted  bool
		blocking  string
		inSummary string
	}{
		{"read only", cfg("read_only", "1.2.3.4"), false, true, "", "read-only"},
		{"read only, no IP", cfg("read_only", ""), false, true, "", "binding the key"},
		{"trade key, trading off", cfg("read_only,trade", "1.2.3.4"), false, false, "trade", "trading is turned off"},
		{"trade key, trading on", cfg("read_only,trade", ""), true, true, "", "14 days"},
		{"read key, trading on", cfg("read_only", "1.2.3.4"), true, true, "", "refuse orders"},
		{"withdraw, trading on", cfg("read_only,withdraw,trade", "1.2.3.4"), true, false, "withdraw", "Withdraw"},
		{"unknown permission", cfg("read_only,transfer", "1.2.3.4"), true, false, "transfer", "does not recognise"},
		{"no read", cfg("trade", "1.2.3.4"), true, false, "", "Read permission"},
		{"empty", cfg("", ""), false, false, "", "Read permission"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := EvaluatePermissions(tc.cfg, tc.trading, false)
			if p.Accepted != tc.accepted || strings.Join(p.BlockingPermissions, ",") != tc.blocking || !strings.Contains(p.Summary, tc.inSummary) {
				t.Fatalf("%+v", p)
			}
			if p.AccountMode != "futures" || p.PositionMode != "long_short" {
				t.Fatalf("modes %+v", p)
			}
		})
	}
}
