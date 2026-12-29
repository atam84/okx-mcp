// Package okx implements the OKX v5 REST endpoints this server needs. Every
// request goes through a fixed allowlist of (method, path) entries sent to one
// pinned host; nothing outside it can be sent. The endpoints that place, amend
// or cancel orders and close positions are refused by the client itself unless
// it was built with trading enabled.
package okx

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// ProductionURL is the REST host OKX documents for both production and
	// demo trading; demo requests add the x-simulated-trading header.
	ProductionURL    = "https://openapi.okx.com"
	maxResponseBytes = 32 << 20
	timeResyncAfter  = 15 * time.Minute
	// orderExpiry is sent as expTime on place and amend requests: OKX discards
	// a request still queued after it, so a delayed order never reaches the
	// book long after the user decided on it.
	orderExpiry = 10 * time.Second
	// OKX rate limits are counted over 2-second windows.
	rateLimitPause  = 2 * time.Second
	timestampLayout = "2006-01-02T15:04:05.000Z"
)

type endpoint struct {
	signed bool
	// write marks orders, position closes and the optional leverage setting.
	write bool
	// expiry sends the expTime header.
	expiry bool
}

// allowedEndpoints is the complete set of requests this program can make,
// keyed by method and path. There is no transfer, withdrawal, general
// account configuration, sub-account or Earn purchase/redemption endpoint
// here; deposit and withdrawal histories are read-only GETs.
var allowedEndpoints = map[string]endpoint{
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

// ErrNoCredentials is returned by signed calls on a client built without Auth.
var ErrNoCredentials = errors.New("no OKX API credentials configured")

// ErrTradingDisabled is returned for order endpoints when trading is off.
var ErrTradingDisabled = errors.New("trading is disabled in this server; start it with -enable-trading (or OKX_ENABLE_TRADING=true) to place, amend or cancel orders")

// Auth holds what signed requests need. The key and passphrase travel in
// headers; the secret only signs.
type Auth struct {
	APIKey     string
	Secret     string
	Passphrase string
}

// Options configure a client.
type Options struct {
	// Auth is nil for a client that only reads public market data.
	Auth *Auth
	// Demo sends every request to OKX demo trading (simulated funds). Demo
	// trading needs its own API key, created in demo mode on OKX.
	Demo bool
	// Trading allows the order endpoints.
	Trading bool
	// MaxLeverage separately permits isolated linear swap settings when positive.
	MaxLeverage int
	// OnSigned, when set, is called after each successful signed request,
	// with write true for order and leverage requests.
	OnSigned func(at time.Time, write bool)
}

type Client struct {
	http        *http.Client
	baseURL     string
	auth        *Auth
	demo        bool
	trading     bool
	maxLeverage int
	onSigned    func(time.Time, bool)
	now         func() time.Time

	mu           sync.Mutex
	offsetMillis int64
	syncedAt     time.Time
	pausedUntil  time.Time
}

const (
	pingAfter   = 5 * time.Second
	pingTimeout = 5 * time.Second
)

// newTransport shares one HTTP/2 connection between requests. When the
// machine changes network or address, that connection dies without being
// closed, and Go would keep sending requests into it until the system gives
// up, about 15 minutes later. A ping after a silence tells: without an
// answer the connection is dropped and the next request opens another.
func newTransport(after, timeout time.Duration) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: after, PingTimeout: timeout}
	return transport
}

// NewProductionClient talks to OKX's REST host over HTTPS. HTTPS_PROXY is
// intentionally ignored so credentials are never sent through a proxy set up
// unintentionally, and redirects are not followed.
func NewProductionClient(opts Options) (*Client, error) {
	if a := opts.Auth; a != nil && (strings.TrimSpace(a.APIKey) == "" || a.Secret == "" || a.Passphrase == "") {
		return nil, errors.New("API key, secret key and passphrase must all be set")
	}
	httpClient := &http.Client{Timeout: 15 * time.Second, Transport: newTransport(pingAfter, pingTimeout),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return newClient(ProductionURL, httpClient, opts), nil
}

func newClient(baseURL string, httpClient *http.Client, opts Options) *Client {
	return &Client{http: httpClient, baseURL: baseURL, auth: opts.Auth, demo: opts.Demo, trading: opts.Trading, maxLeverage: opts.MaxLeverage, onSigned: opts.OnSigned, now: time.Now}
}

// HasCredentials reports whether signed (account) endpoints can be called.
func (c *Client) HasCredentials() bool { return c.auth != nil }

// Demo reports whether requests go to OKX demo trading.
func (c *Client) Demo() bool { return c.demo }

// APIError is an OKX response with a non-zero code or a non-200 status.
// Message keeps OKX's text only for order and parameter errors, which the
// model needs to correct an order; authentication and system errors (50xxx)
// keep only their code, so nothing the server echoes back, such as the caller's
// IP address, reaches logs or the model.
type APIError struct {
	Path   string
	Status int
	// Code is OKX's top-level code, a string such as "51000".
	Code string
	// SCode is the per-operation code of an order request, when OKX gives one.
	SCode   string
	Message string
}

var errorHints = map[string]string{
	"50001": "OKX service temporarily unavailable; try again later",
	"50004": "OKX timed out; the request may or may not have been processed",
	"50011": "rate limited; wait a few seconds",
	"50013": "OKX systems are busy; try again later",
	"50026": "OKX system error; try again later",
	"50101": "this key belongs to the other environment: demo-trading keys need demo mode (-demo or OKX_DEMO=true), live keys need it off",
	"50102": "request timestamp expired; check the system clock",
	"50103": "API key missing",
	"50104": "passphrase missing",
	"50105": "passphrase incorrect; use the passphrase chosen when the API key was created",
	"50110": "this IP address is not on the API key's IP allowlist",
	"50111": "invalid API key; check it was copied completely",
	"50113": "signature rejected; the secret key does not match this API key",
	"50114": "invalid authorization",
	"50119": "API key not found; it was deleted or copied incompletely",
	"50120": "the API key lacks the permission this request needs (Trade for orders)",
	"50121": "OKX does not accept requests from this IP address",
	"51001": "unknown instrument; use IDs such as BTC-USDT (Spot) or BTC-USDT-SWAP (perpetual)",
}

func (e *APIError) Error() string {
	code := e.Code
	if e.SCode != "" {
		code = e.SCode
	}
	detail := errorHints[code]
	if e.Message != "" {
		if detail != "" {
			detail += ": "
		}
		detail += e.Message
	}
	if detail == "" {
		detail = "check the request, the key's permissions, its IP allowlist and the system clock"
	}
	return fmt.Sprintf("%s: HTTP %d, OKX error code %s (%s)", e.Path, e.Status, code, detail)
}

// IsCredentialError reports whether OKX rejected the key, passphrase,
// signature, IP or environment, as opposed to a network or order problem.
func (e *APIError) IsCredentialError() bool {
	switch e.Code {
	case "50101", "50105", "50110", "50111", "50113", "50114", "50119":
		return true
	}
	return false
}

// outcomeUnknownCodes are OKX errors after which a write request may still
// have been executed.
var outcomeUnknownCodes = map[string]bool{"50001": true, "50004": true, "50013": true, "50026": true}

// TransportError means no valid response arrived. For a write request, the
// order may or may not have reached OKX.
type TransportError struct {
	Path   string
	Reason string
}

func (e *TransportError) Error() string { return e.Path + ": " + e.Reason }

// OutcomeUnknown reports whether a failed write request may still have been
// executed by OKX, so it must be checked before it is sent again.
func OutcomeUnknown(err error) bool {
	var transport *TransportError
	if errors.As(err, &transport) {
		return true
	}
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.SCode == "" && outcomeUnknownCodes[apiErr.Code]
}

// RateLimitError means OKX answered HTTP 429 or a rate-limit code. The client
// refuses all requests until Until.
type RateLimitError struct {
	Until time.Time
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("OKX rate limit: requests paused until %s; the request was not executed",
		e.Until.UTC().Format("15:04:05 MST"))
}

// cleanMessage keeps a short, printable OKX message, or nothing for
// authentication and system errors.
func cleanMessage(code, msg string) string {
	if code == "" || strings.HasPrefix(code, "50") {
		return ""
	}
	msg = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return ' '
	}, strings.TrimSpace(msg))
	if runes := []rune(msg); len(runes) > 200 {
		msg = string(runes[:200]) + "…"
	}
	return msg
}

func (c *Client) call(ctx context.Context, method, path string, query url.Values, body, out any) error {
	ep, ok := allowedEndpoints[method+" "+path]
	if !ok {
		return fmt.Errorf("%s %s is not on the endpoint allowlist", method, path)
	}
	if ep.write && !c.trading {
		return ErrTradingDisabled
	}
	if path == leveragePath {
		if err := c.validateLeverage(body); err != nil {
			return err
		}
	}
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return fmt.Errorf("%s: encode request", path)
		}
	}
	if ep.signed {
		if c.auth == nil {
			return ErrNoCredentials
		}
		if err := c.ensureTimeSync(ctx); err != nil {
			return fmt.Errorf("server time: %w", err)
		}
	}
	err := c.do(ctx, method, path, ep, query, payload, out)
	var apiErr *APIError
	if !ep.write && ep.signed && errors.As(err, &apiErr) && apiErr.Code == "50102" {
		// The clock drifted since the last sync. OKX rejected the request
		// before processing it, so resyncing and resending is safe.
		if err := c.syncServerTime(ctx); err != nil {
			return fmt.Errorf("server time: %w", err)
		}
		err = c.do(ctx, method, path, ep, query, payload, out)
	}
	if err == nil && ep.signed && c.onSigned != nil {
		c.onSigned(c.now(), ep.write)
	}
	return err
}

func sign(secret, prehash string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(prehash))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (c *Client) do(ctx context.Context, method, path string, ep endpoint, query url.Values, payload []byte, out any) error {
	c.mu.Lock()
	pausedUntil := c.pausedUntil
	c.mu.Unlock()
	if c.now().Before(pausedUntil) {
		return &RateLimitError{Until: pausedUntil}
	}

	requestPath := path
	// Commas stay literal, as OKX's own SDK sends them (ordType=conditional,oco);
	// the signature covers exactly the query string sent.
	if encoded := strings.ReplaceAll(query.Encode(), "%2C", ","); encoded != "" {
		requestPath += "?" + encoded
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+requestPath, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("prepare %s", path)
	}
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.demo {
		req.Header.Set("x-simulated-trading", "1")
	}
	if ep.signed {
		now := c.serverNow()
		timestamp := now.UTC().Format(timestampLayout)
		req.Header.Set("OK-ACCESS-KEY", c.auth.APIKey)
		req.Header.Set("OK-ACCESS-SIGN", sign(c.auth.Secret, timestamp+method+requestPath+string(payload)))
		req.Header.Set("OK-ACCESS-TIMESTAMP", timestamp)
		req.Header.Set("OK-ACCESS-PASSPHRASE", c.auth.Passphrase)
		if ep.expiry {
			req.Header.Set("expTime", strconv.FormatInt(now.Add(orderExpiry).UnixMilli(), 10))
		}
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// Never print the *url.Error itself: it repeats the full URL.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return &TransportError{Path: path, Reason: fmt.Sprintf("request failed (check network/TLS): %v", err)}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return &TransportError{Path: path, Reason: "reading the response failed"}
	}
	if len(data) > maxResponseBytes {
		return fmt.Errorf("%s: response exceeds 32 MiB limit", path)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return c.pause(resp)
	}
	var envelope struct {
		Code Text            `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		if resp.StatusCode != http.StatusOK {
			return &APIError{Path: path, Status: resp.StatusCode}
		}
		return &TransportError{Path: path, Reason: "invalid JSON response"}
	}
	code := string(envelope.Code)
	if code == "50011" || code == "50061" {
		return c.pause(resp)
	}
	// Batch requests can contain both successes and failures. Preserve
	// every row instead of turning the first rejection into a global error.
	if path == batchPath && resp.StatusCode == http.StatusOK && (code == "1" || code == "2") {
		acks, ok := out.(*[]OrderAck)
		if ok && json.Unmarshal(envelope.Data, acks) == nil && len(*acks) > 0 {
			return nil
		}
	}
	if resp.StatusCode != http.StatusOK || code != "0" {
		apiErr := &APIError{Path: path, Status: resp.StatusCode, Code: code}
		// Order operations report a code per order in data.
		var items []struct {
			SCode Text   `json:"sCode"`
			SMsg  string `json:"sMsg"`
		}
		if json.Unmarshal(envelope.Data, &items) == nil {
			for _, item := range items {
				if s := string(item.SCode); s != "" && s != "0" {
					apiErr.SCode, apiErr.Message = s, cleanMessage(s, item.SMsg)
					break
				}
			}
		}
		if apiErr.SCode == "" {
			apiErr.Message = cleanMessage(code, envelope.Msg)
		}
		return apiErr
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return &TransportError{Path: path, Reason: "unexpected response format"}
	}
	return nil
}

// pause records OKX's rate limit so later calls fail fast instead of being
// rejected again.
func (c *Client) pause(resp *http.Response) error {
	wait := rateLimitPause
	if s, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && s > 0 {
		wait = time.Duration(s) * time.Second
	}
	until := c.now().Add(wait)
	c.mu.Lock()
	if until.After(c.pausedUntil) {
		c.pausedUntil = until
	}
	c.mu.Unlock()
	return &RateLimitError{Until: until}
}

func (c *Client) serverNow() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now().Add(time.Duration(c.offsetMillis) * time.Millisecond)
}

func (c *Client) ensureTimeSync(ctx context.Context) error {
	c.mu.Lock()
	fresh := !c.syncedAt.IsZero() && c.now().Sub(c.syncedAt) < timeResyncAfter
	c.mu.Unlock()
	if fresh {
		return nil
	}
	return c.syncServerTime(ctx)
}

// syncServerTime uses the request midpoint to account approximately for
// network latency. OKX rejects signed requests more than 30 s off its clock.
func (c *Client) syncServerTime(ctx context.Context) error {
	var response []struct {
		Ts Text `json:"ts"`
	}
	start := c.now()
	if err := c.do(ctx, http.MethodGet, "/api/v5/public/time", allowedEndpoints["GET /api/v5/public/time"], nil, nil, &response); err != nil {
		return err
	}
	end := c.now()
	if len(response) == 0 {
		return errors.New("OKX returned no server time")
	}
	serverMillis, err := strconv.ParseInt(string(response[0].Ts), 10, 64)
	if err != nil || serverMillis <= 0 {
		return errors.New("OKX returned an invalid server time")
	}
	midpoint := start.Add(end.Sub(start) / 2)
	c.mu.Lock()
	c.offsetMillis = serverMillis - midpoint.UnixMilli()
	c.syncedAt = end
	c.mu.Unlock()
	return nil
}

// first returns the single object OKX wraps in a data array.
func first[T any](items []T, what string) (T, error) {
	var zero T
	if len(items) == 0 {
		return zero, fmt.Errorf("OKX returned no %s", what)
	}
	return items[0], nil
}
