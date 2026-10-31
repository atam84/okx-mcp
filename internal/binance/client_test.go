package binance

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHMACSignatureKnownVector(t *testing.T) {
	// Example from Binance's request-security documentation.
	secret := "NhqPtmdSJYdKjVHjA7PZj4Mge3R5YNiP1e3UZjInClVN65XAbvqqM6A7H5fATj0j"
	payload := "symbol=LTCBTC&side=BUY&type=LIMIT&timeInForce=GTC&quantity=1&price=0.1&recvWindow=5000&timestamp=1499827319559"
	want := "c8db56825ae71d6d79447849e617115f4a920fa2acdcab2b053c4b2838bd6b71"
	if got := hmacSignature(secret, payload); got != want {
		t.Fatalf("HMAC mismatch: %s", got)
	}
}

func TestAllowlistIsExactlyTheReadOnlySet(t *testing.T) {
	// Adding an endpoint must be a deliberate, reviewed change to this test.
	want := map[string]endpoint{
		"/api/v3/time":                     {http.MethodGet, false, false},
		"/api/v3/exchangeInfo":             {http.MethodGet, false, false},
		"/api/v3/ticker/price":             {http.MethodGet, false, false},
		"/api/v3/account":                  {http.MethodGet, true, false},
		"/api/v3/openOrders":               {http.MethodGet, true, false},
		"/sapi/v1/account/apiRestrictions": {http.MethodGet, true, false},
		"/sapi/v1/asset/get-funding-asset": {http.MethodPost, true, false},
		"/fapi/v3/account":                 {http.MethodGet, true, true},
		"/fapi/v3/positionRisk":            {http.MethodGet, true, true},
		"/fapi/v1/openOrders":              {http.MethodGet, true, true},
		"/fapi/v1/openAlgoOrders":          {http.MethodGet, true, true},
	}
	if !maps.Equal(allowedEndpoints, want) {
		t.Fatalf("allowlist changed: %v", allowedEndpoints)
	}
	// Listing open orders is read-only; the same paths with DELETE would
	// cancel them, so the method must stay pinned to GET.
	for path, ep := range allowedEndpoints {
		if strings.Contains(strings.ToLower(path), "order") && ep.method != http.MethodGet {
			t.Errorf("%s allows %s", path, ep.method)
		}
	}
}

func TestUnlistedEndpointIsNeverSent(t *testing.T) {
	var requests int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests++ }))
	defer server.Close()
	c := newClient(server.URL, server.Client(), hmacAuth(t))
	for _, path := range []string{"/api/v3/order", "/sapi/v1/capital/withdraw/apply", "/sapi/v1/asset/transfer",
		"/fapi/v1/order", "/fapi/v1/algoOrder", "/fapi/v1/leverage", "/fapi/v1/allOpenOrders"} {
		var out any
		if err := c.call(context.Background(), path, nil, &out); err == nil {
			t.Errorf("%s was allowed", path)
		}
	}
	if requests != 0 {
		t.Fatalf("%d requests reached the server", requests)
	}
}

// mockBinance records calls and verifies signatures with the given verifier.
type mockBinance struct {
	t      *testing.T
	verify func(payload, signature string) bool
	mu     sync.Mutex
	calls  []string
	handle func(w http.ResponseWriter, r *http.Request) bool
}

func (m *mockBinance) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	m.calls = append(m.calls, r.Method+" "+r.URL.Path)
	m.mu.Unlock()
	if m.handle != nil && m.handle(w, r) {
		return
	}
	if strings.Contains(r.URL.RawQuery, "signature=") {
		raw := r.URL.RawQuery
		i := strings.LastIndex(raw, "&signature=")
		sig, err := url.QueryUnescape(raw[i+len("&signature="):])
		if i < 0 || err != nil || !m.verify(raw[:i], sig) {
			m.t.Errorf("%s: bad signature", r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"code":-1022}`)
			return
		}
		if r.Header.Get("X-MBX-APIKEY") != "testkey" {
			m.t.Errorf("%s: API key header missing", r.URL.Path)
		}
		if r.URL.Query().Get("recvWindow") != recvWindow || r.URL.Query().Get("timestamp") == "" {
			m.t.Errorf("%s: timestamp/recvWindow missing", r.URL.Path)
		}
	}
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v3/time":
		_, _ = fmt.Fprintf(w, `{"serverTime":%d}`, time.Now().UnixMilli()+10000)
	case "GET /api/v3/account":
		if r.URL.Query().Get("omitZeroBalances") != "true" {
			m.t.Error("omitZeroBalances not set")
		}
		_, _ = fmt.Fprint(w, `{"balances":[{"asset":"BTC","free":"0.001","locked":"0.002"}]}`)
	case "GET /api/v3/openOrders":
		_, _ = fmt.Fprint(w, `[{"symbol":"BTCUSDT","orderId":7,"orderListId":-1,"price":"60000.00","origQty":"0.001",
			"executedQty":"0","status":"NEW","type":"LIMIT","side":"BUY","stopPrice":"0.00","time":1761955200000}]`)
	case "POST /sapi/v1/asset/get-funding-asset":
		_, _ = fmt.Fprint(w, `[{"asset":"USDT","free":"1","locked":"0","freeze":"2","withdrawing":"0","btcValuation":"0"}]`)
	case "GET /sapi/v1/account/apiRestrictions":
		_, _ = fmt.Fprint(w, `{"ipRestrict":true,"createTime":1623840271000,"enableReading":true,"enableWithdrawals":false,"enableSpotAndMarginTrading":false}`)
	default:
		m.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}
}

func hmacAuth(t *testing.T) *Auth {
	signer, err := NewHMACSigner("testsecret")
	if err != nil {
		t.Fatal(err)
	}
	return &Auth{APIKey: "testkey", Signer: signer}
}

func TestHMACSignedAccountAndTimeSync(t *testing.T) {
	m := &mockBinance{t: t, verify: func(payload, sig string) bool { return sig == hmacSignature("testsecret", payload) }}
	server := httptest.NewTLSServer(m)
	defer server.Close()
	c := newClient(server.URL, server.Client(), hmacAuth(t))
	a, err := c.SpotAccount(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Balances) != 1 || a.Balances[0].Locked != "0.002" {
		t.Fatalf("unexpected account %+v", a)
	}
	if c.offsetMillis < 8000 || c.offsetMillis > 12000 {
		t.Errorf("clock offset %d", c.offsetMillis)
	}
	// A second call within the resync window must not hit /api/v3/time again.
	if _, err := c.SpotAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(m.calls, ","); got != "GET /api/v3/time,GET /api/v3/account,GET /api/v3/account" {
		t.Fatalf("unexpected calls %s", got)
	}
}

func TestEd25519SignedFundingRequest(t *testing.T) {
	privatePEM, err := GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	key, err := ParseEd25519PrivateKey(privatePEM)
	if err != nil {
		t.Fatal(err)
	}
	public := key.Public().(ed25519.PublicKey)
	signer, err := NewEd25519Signer(privatePEM)
	if err != nil {
		t.Fatal(err)
	}
	m := &mockBinance{t: t, verify: func(payload, sig string) bool {
		raw, err := base64.StdEncoding.DecodeString(sig)
		return err == nil && ed25519.Verify(public, []byte(payload), raw)
	}}
	server := httptest.NewTLSServer(m)
	defer server.Close()
	c := newClient(server.URL, server.Client(), &Auth{APIKey: "testkey", Signer: signer})
	assets, err := c.FundingAssets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(assets) != 1 || assets[0].Freeze != "2" {
		t.Fatalf("unexpected funding %+v", assets)
	}
	if m.calls[len(m.calls)-1] != "POST /sapi/v1/asset/get-funding-asset" {
		t.Fatalf("unexpected calls %v", m.calls)
	}
}

func TestFuturesRequestsGoOnlyToFuturesHost(t *testing.T) {
	spot := &mockBinance{t: t, verify: func(payload, sig string) bool { return sig == hmacSignature("testsecret", payload) }}
	spotServer := httptest.NewTLSServer(spot)
	defer spotServer.Close()

	var futuresCalls []string
	futuresServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		futuresCalls = append(futuresCalls, r.Method+" "+r.URL.Path)
		raw := r.URL.RawQuery
		i := strings.LastIndex(raw, "&signature=")
		if i < 0 || r.Header.Get("X-MBX-APIKEY") != "testkey" {
			t.Errorf("%s: unsigned futures request", r.URL.Path)
		} else if sig, _ := url.QueryUnescape(raw[i+len("&signature="):]); sig != hmacSignature("testsecret", raw[:i]) {
			t.Errorf("%s: bad signature", r.URL.Path)
		}
		switch r.URL.Path {
		case "/fapi/v3/account":
			_, _ = fmt.Fprint(w, `{"totalWalletBalance":"126.7","totalMaintMargin":"1.2","totalMarginBalance":"120.1",
				"assets":[{"asset":"USDT","walletBalance":"126.7","marginBalance":"120.1"}]}`)
		case "/fapi/v3/positionRisk":
			_, _ = fmt.Fprint(w, `[{"symbol":"ETHUSDT","positionSide":"BOTH","positionAmt":"-0.5","entryPrice":"2400",
				"markPrice":"2300","unRealizedProfit":"50","liquidationPrice":"2900","notional":"-1150",
				"marginAsset":"USDT","isolatedWallet":"0","positionInitialMargin":"115","adl":2,"updateTime":1761955200000}]`)
		case "/fapi/v1/openOrders":
			_, _ = fmt.Fprint(w, `[]`)
		case "/fapi/v1/openAlgoOrders":
			// Numbers where strings might be expected must still decode.
			_, _ = fmt.Fprint(w, `[{"algoId":2148627,"algoType":"CONDITIONAL","orderType":"STOP_MARKET","symbol":"ETHUSDT",
				"side":"BUY","algoStatus":"NEW","triggerPrice":"2600.00","quantity":0.5,"reduceOnly":true,"createTime":1761955200000}]`)
		default:
			t.Errorf("unexpected futures request %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer futuresServer.Close()

	c := newClient(spotServer.URL, spotServer.Client(), hmacAuth(t))
	c.futuresURL = futuresServer.URL
	ctx := context.Background()

	orders, err := c.SpotOpenOrders(ctx)
	if err != nil || len(orders) != 1 || orders[0].Price != "60000.00" || orders[0].OrderID != "7" {
		t.Fatalf("spot open orders %+v, %v", orders, err)
	}
	account, err := c.FuturesAccountInfo(ctx)
	if err != nil || account.TotalMaintMargin != "1.2" || len(account.Assets) != 1 {
		t.Fatalf("futures account %+v, %v", account, err)
	}
	positions, err := c.FuturesPositions(ctx)
	if err != nil || len(positions) != 1 || positions[0].UnrealizedProfit != "50" || positions[0].ADL != "2" {
		t.Fatalf("futures positions %+v, %v", positions, err)
	}
	if _, err := c.FuturesOpenOrders(ctx); err != nil {
		t.Fatal(err)
	}
	algo, err := c.FuturesOpenAlgoOrders(ctx)
	if err != nil || len(algo) != 1 || algo[0].Quantity != "0.5" || algo[0].ReduceOnly != "true" || algo[0].AlgoID != "2148627" {
		t.Fatalf("algo orders %+v, %v", algo, err)
	}

	for _, call := range spot.calls {
		if strings.Contains(call, "/fapi/") {
			t.Errorf("futures request sent to the spot host: %s", call)
		}
	}
	want := "GET /fapi/v3/account,GET /fapi/v3/positionRisk,GET /fapi/v1/openOrders,GET /fapi/v1/openAlgoOrders"
	if got := strings.Join(futuresCalls, ","); got != want {
		t.Fatalf("futures calls %s, want %s", got, want)
	}
}

func TestProductionHostsArePinned(t *testing.T) {
	c, err := NewProductionClient(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.baseURL != "https://api.binance.com" || c.futuresURL != "https://fapi.binance.com" {
		t.Fatalf("hosts %s, %s", c.baseURL, c.futuresURL)
	}
}

func TestTextDecoding(t *testing.T) {
	var v struct{ A, B, C, D, E Text }
	if err := json.Unmarshal([]byte(`{"A":"1.50","B":2.25,"C":true,"D":null,"E":-7}`), &v); err != nil {
		t.Fatal(err)
	}
	if v.A != "1.50" || v.B != "2.25" || v.C != "true" || v.D != "" || v.E != "-7" {
		t.Fatalf("decoded %+v", v)
	}
	if err := json.Unmarshal([]byte(`{"A":{"x":1}}`), &v); err == nil {
		t.Fatal("object accepted as Text")
	}
}

func TestEd25519PublicKeyPEM(t *testing.T) {
	privatePEM, err := GenerateEd25519Key()
	if err != nil {
		t.Fatal(err)
	}
	public, err := Ed25519PublicKeyPEM(privatePEM)
	if err != nil {
		t.Fatal(err)
	}
	// Binance's sample Ed25519 public keys are SPKI PEM starting with this prefix.
	if !strings.HasPrefix(string(public), "-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA") {
		t.Fatalf("unexpected public key PEM:\n%s", public)
	}
	if _, err := NewEd25519Signer([]byte("-----BEGIN ENCRYPTED PRIVATE KEY-----\nAA==\n-----END ENCRYPTED PRIVATE KEY-----\n")); err == nil {
		t.Fatal("encrypted key must be rejected")
	}
}

func TestClockDriftResyncsOnceAndRetries(t *testing.T) {
	rejected := false
	m := &mockBinance{t: t, verify: func(payload, sig string) bool { return sig == hmacSignature("testsecret", payload) }}
	m.handle = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/api/v3/account" && !rejected {
			rejected = true
			w.WriteHeader(http.StatusBadRequest)
			_, _ = fmt.Fprint(w, `{"code":-1021,"msg":"Timestamp for this request is outside of the recvWindow."}`)
			return true
		}
		return false
	}
	server := httptest.NewTLSServer(m)
	defer server.Close()
	c := newClient(server.URL, server.Client(), hmacAuth(t))
	if _, err := c.SpotAccount(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := "GET /api/v3/time,GET /api/v3/account,GET /api/v3/time,GET /api/v3/account"
	if got := strings.Join(m.calls, ","); got != want {
		t.Fatalf("calls %s, want %s", got, want)
	}
}

func TestRateLimitPausesFurtherRequests(t *testing.T) {
	m := &mockBinance{t: t}
	m.handle = func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	}
	server := httptest.NewTLSServer(m)
	defer server.Close()
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	c := newClient(server.URL, server.Client(), nil)
	c.now = func() time.Time { return now }

	_, err := c.Prices(context.Background())
	var rl *RateLimitError
	if !errors.As(err, &rl) || !rl.Until.Equal(now.Add(30*time.Second)) {
		t.Fatalf("expected rate limit until +30s, got %v", err)
	}
	now = now.Add(29 * time.Second)
	if _, err := c.Prices(context.Background()); !errors.As(err, &rl) {
		t.Fatalf("expected paused error, got %v", err)
	}
	if len(m.calls) != 1 {
		t.Fatalf("paused client still sent requests: %v", m.calls)
	}
	now = now.Add(2 * time.Second)
	_, _ = c.Prices(context.Background())
	if len(m.calls) != 2 {
		t.Fatalf("client did not resume after Retry-After: %v", m.calls)
	}
}

func TestAPIErrorRedactsDetails(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/time" {
			_, _ = fmt.Fprintf(w, `{"serverTime":%d}`, time.Now().UnixMilli())
			return
		}
		w.WriteHeader(401)
		_, _ = w.Write([]byte(`{"code":-2015,"msg":"SECRET_DO_NOT_LEAK"}`))
	}))
	defer server.Close()
	signer, _ := NewHMACSigner("my-test-secret")
	c := newClient(server.URL, server.Client(), &Auth{APIKey: "my-test-key", Signer: signer})
	_, err := c.SpotAccount(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || !apiErr.IsCredentialError() {
		t.Fatalf("expected credential APIError, got %v", err)
	}
	assertRedacted(t, err.Error(), "SECRET_DO_NOT_LEAK")
}

func TestNetworkErrorRedactsSignedURL(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	httpClient := server.Client()
	server.Close()
	signer, _ := NewHMACSigner("my-test-secret")
	c := newClient(server.URL, httpClient, &Auth{APIKey: "my-test-key", Signer: signer})
	c.syncedAt = time.Now() // skip time sync so the signed request itself fails
	_, err := c.SpotAccount(context.Background())
	if err == nil {
		t.Fatal("expected a network error")
	}
	assertRedacted(t, err.Error())
}

func assertRedacted(t *testing.T, msg string, extra ...string) {
	t.Helper()
	for _, v := range append([]string{"my-test-key", "my-test-secret", "signature=", "timestamp="}, extra...) {
		if strings.Contains(msg, v) {
			t.Fatalf("sensitive info leaked: %s", msg)
		}
	}
}

func TestEvaluateRestrictions(t *testing.T) {
	parse := func(s string) map[string]json.RawMessage {
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(s), &raw); err != nil {
			t.Fatal(err)
		}
		return raw
	}
	readOnly := EvaluateRestrictions(parse(`{"ipRestrict":true,"createTime":1623840271000,"enableReading":true,
		"enableWithdrawals":false,"enableInternalTransfer":false,"enableMargin":false,"enableFutures":false,
		"permitsUniversalTransfer":false,"enableVanillaOptions":false,"enableFixApiTrade":false,
		"enableFixReadOnly":true,"enableSpotAndMarginTrading":false,"enablePortfolioMarginTrading":false}`))
	if !readOnly.ReadOnly || !readOnly.IPRestricted || len(readOnly.BlockingPermissions) != 0 || readOnly.KeyCreatedAt != "2021-06-16T10:44:31Z" {
		t.Fatalf("read-only key rejected: %+v", readOnly)
	}

	// The sample response in Binance's docs is NOT read-only.
	sample := EvaluateRestrictions(parse(`{"ipRestrict":false,"createTime":1623840271000,"enableReading":true,
		"enableWithdrawals":false,"enableInternalTransfer":true,"enableMargin":false,"enableFutures":false,
		"permitsUniversalTransfer":true,"enableVanillaOptions":false,"enableFixApiTrade":false,
		"enableFixReadOnly":true,"enableSpotAndMarginTrading":false,"enablePortfolioMarginTrading":true}`))
	want := []string{"enableInternalTransfer", "enablePortfolioMarginTrading", "permitsUniversalTransfer"}
	if sample.ReadOnly || strings.Join(sample.BlockingPermissions, ",") != strings.Join(want, ",") {
		t.Fatalf("docs sample accepted or wrong blockers: %+v", sample)
	}

	future := EvaluateRestrictions(parse(`{"enableReading":true,"enableSomethingNew":true}`))
	if future.ReadOnly {
		t.Fatal("unknown permission flag must fail closed")
	}
	noRead := EvaluateRestrictions(parse(`{"enableReading":false}`))
	if noRead.ReadOnly || noRead.ReadingEnabled {
		t.Fatal("key without Reading must be rejected")
	}
}
