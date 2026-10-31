// Package binance implements only the read-only Binance endpoints needed to
// value a portfolio and show open orders and positions. Every request goes
// through a fixed allowlist of (method, path, host) entries; nothing outside it
// can be sent.
package binance

import (
	"context"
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
)

const (
	productionURL        = "https://api.binance.com"
	productionFuturesURL = "https://fapi.binance.com"
	maxResponseBytes     = 32 << 20
	recvWindow           = "5000"
	timeResyncAfter      = 15 * time.Minute
)

type endpoint struct {
	method string
	signed bool
	// futures sends the request to the USDⓈ-M Futures host instead of the
	// Spot host.
	futures bool
}

// allowedEndpoints is the complete set of requests this program can make.
// The method is pinned per path rather than "GET only" because Binance serves
// some reads over POST (the Funding wallet). None of these place, change or
// cancel orders, move funds or change account settings: the order endpoints
// below only list orders that are already open, and the trade endpoints only
// list trades that have already filled.
var allowedEndpoints = map[string]endpoint{
	"/api/v3/time":                     {http.MethodGet, false, false},
	"/api/v3/exchangeInfo":             {http.MethodGet, false, false},
	"/api/v3/ticker/price":             {http.MethodGet, false, false},
	"/api/v3/account":                  {http.MethodGet, true, false},
	"/api/v3/openOrders":               {http.MethodGet, true, false},
	"/api/v3/myTrades":                 {http.MethodGet, true, false},
	"/sapi/v1/account/apiRestrictions": {http.MethodGet, true, false},
	"/sapi/v1/asset/get-funding-asset": {http.MethodPost, true, false},
	"/fapi/v3/account":                 {http.MethodGet, true, true},
	"/fapi/v3/positionRisk":            {http.MethodGet, true, true},
	"/fapi/v1/openOrders":              {http.MethodGet, true, true},
	"/fapi/v1/openAlgoOrders":          {http.MethodGet, true, true},
	"/fapi/v1/userTrades":              {http.MethodGet, true, true},
}

// ErrNoCredentials is returned by signed calls on a client built without Auth.
var ErrNoCredentials = errors.New("no Binance API credentials configured")

// Auth holds what signed requests need. The API key travels in the
// X-MBX-APIKEY header; the signing secret or private key stays in Signer.
type Auth struct {
	APIKey string
	Signer Signer
}

type Client struct {
	http       *http.Client
	baseURL    string
	futuresURL string
	auth       *Auth
	now        func() time.Time

	mu           sync.Mutex
	offsetMillis int64
	syncedAt     time.Time
	pausedUntil  time.Time
}

// NewProductionClient talks to Binance's production Spot and USDⓈ-M Futures
// API hosts over HTTPS. A nil auth gives a client that can only fetch public
// market data. HTTPS_PROXY is intentionally ignored so credentials are never
// sent through a proxy configured unintentionally, and redirects are not
// followed.
func NewProductionClient(auth *Auth) (*Client, error) {
	if auth != nil && (strings.TrimSpace(auth.APIKey) == "" || auth.Signer == nil) {
		return nil, errors.New("API key and signer must both be set")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	httpClient := &http.Client{Timeout: 15 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c := newClient(productionURL, httpClient, auth)
	c.futuresURL = productionFuturesURL
	return c, nil
}

// newClient sends Spot and Futures requests to the same baseURL; tests point
// futuresURL elsewhere when they need to tell the two hosts apart.
func newClient(baseURL string, httpClient *http.Client, auth *Auth) *Client {
	return &Client{http: httpClient, baseURL: baseURL, futuresURL: baseURL, auth: auth, now: time.Now}
}

// HasCredentials reports whether signed (account) endpoints can be called.
func (c *Client) HasCredentials() bool { return c.auth != nil }

// APIError is a non-200 Binance response. It keeps the HTTP status and
// Binance's numeric code only: the response message is dropped so nothing the
// server echoes back can leak into logs or the model's context.
type APIError struct {
	Path   string
	Status int
	Code   int
}

var errorHints = map[int]string{
	-1021: "request timestamp outside recvWindow; check the system clock",
	-1022: "signature rejected; the secret or private key does not match this API key",
	-1121: "unknown trading pair; use the pair symbol, for example BTCUSDT",
	-2008: "API key not found; check it was copied completely and has not been deleted",
	-2014: "API key format is invalid",
	-2015: "invalid API key, this IP is not on the key's allowlist, or the key lacks Reading permission",
}

func (e *APIError) Error() string {
	hint, ok := errorHints[e.Code]
	if !ok {
		hint = "verify API permissions, IP allowlist, region, and clock"
	}
	return fmt.Sprintf("%s: HTTP %d, Binance error code %d (%s)", e.Path, e.Status, e.Code, hint)
}

// IsCredentialError reports whether Binance rejected the key or signature, as
// opposed to a network, clock or rate-limit problem.
func (e *APIError) IsCredentialError() bool {
	return e.Code == -1022 || e.Code == -2008 || e.Code == -2014 || e.Code == -2015
}

// RateLimitError means Binance answered 429 (rate limited) or 418 (IP banned).
// The client refuses all requests until Until, as Binance requires.
type RateLimitError struct {
	Status int
	Until  time.Time
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("Binance rate limit (HTTP %d): requests paused until %s; do not retry before then",
		e.Status, e.Until.UTC().Format(time.TimeOnly+" MST"))
}

func (c *Client) call(ctx context.Context, path string, query url.Values, out any) error {
	ep, ok := allowedEndpoints[path]
	if !ok {
		return fmt.Errorf("%s is not on the read-only endpoint allowlist", path)
	}
	if ep.signed {
		if c.auth == nil {
			return ErrNoCredentials
		}
		if err := c.ensureTimeSync(ctx); err != nil {
			return fmt.Errorf("server time: %w", err)
		}
	}
	err := c.do(ctx, path, ep, query, out)
	var apiErr *APIError
	if ep.signed && errors.As(err, &apiErr) && apiErr.Code == -1021 {
		// The clock drifted since the last sync: resync once and retry.
		if err := c.syncServerTime(ctx); err != nil {
			return fmt.Errorf("server time: %w", err)
		}
		err = c.do(ctx, path, ep, query, out)
	}
	return err
}

func (c *Client) do(ctx context.Context, path string, ep endpoint, query url.Values, out any) error {
	c.mu.Lock()
	pausedUntil := c.pausedUntil
	c.mu.Unlock()
	if c.now().Before(pausedUntil) {
		return &RateLimitError{Status: http.StatusTooManyRequests, Until: pausedUntil}
	}

	params := url.Values{}
	for k, v := range query {
		params[k] = v
	}
	if ep.signed {
		params.Set("timestamp", strconv.FormatInt(c.serverNowMillis(), 10))
		params.Set("recvWindow", recvWindow)
	}
	encoded := params.Encode()
	if ep.signed {
		encoded += "&signature=" + url.QueryEscape(c.auth.Signer.Sign(encoded))
	}
	target := c.baseURL + path
	if ep.futures {
		// Binance's Spot and Futures servers share one clock, so the offset
		// measured against /api/v3/time is reused here.
		target = c.futuresURL + path
	}
	if encoded != "" {
		target += "?" + encoded
	}

	req, err := http.NewRequestWithContext(ctx, ep.method, target, nil)
	if err != nil {
		return fmt.Errorf("prepare %s", path)
	}
	if ep.signed {
		req.Header.Set("X-MBX-APIKEY", c.auth.APIKey)
	}
	if ep.method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		// Never print the *url.Error itself: signed URLs carry the signature.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("%s: request failed (check network/TLS): %v", path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("%s: read response failed", path)
	}
	if len(data) > maxResponseBytes {
		return fmt.Errorf("%s: response exceeds 32 MiB limit", path)
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusTeapot {
		return c.pause(resp)
	}
	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Code int `json:"code"`
		}
		_ = json.Unmarshal(data, &apiErr)
		return &APIError{Path: path, Status: resp.StatusCode, Code: apiErr.Code}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: invalid JSON response", path)
	}
	return nil
}

// pause records Binance's Retry-After so later calls fail fast instead of
// escalating a rate limit into an IP ban.
func (c *Client) pause(resp *http.Response) error {
	wait := time.Minute
	if resp.StatusCode == http.StatusTeapot {
		wait = 5 * time.Minute
	}
	if s, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && s > 0 {
		wait = time.Duration(s) * time.Second
	}
	until := c.now().Add(wait)
	c.mu.Lock()
	if until.After(c.pausedUntil) {
		c.pausedUntil = until
	}
	c.mu.Unlock()
	return &RateLimitError{Status: resp.StatusCode, Until: until}
}

func (c *Client) serverNowMillis() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now().UnixMilli() + c.offsetMillis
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

// syncServerTime uses the request midpoint to account approximately for network latency.
func (c *Client) syncServerTime(ctx context.Context) error {
	var response struct {
		ServerTime int64 `json:"serverTime"`
	}
	start := c.now()
	if err := c.do(ctx, "/api/v3/time", allowedEndpoints["/api/v3/time"], nil, &response); err != nil {
		return err
	}
	end := c.now()
	if response.ServerTime <= 0 {
		return errors.New("Binance server returned an invalid time")
	}
	midpoint := start.Add(end.Sub(start) / 2)
	c.mu.Lock()
	c.offsetMillis = response.ServerTime - midpoint.UnixMilli()
	c.syncedAt = end
	c.mu.Unlock()
	return nil
}

// Balance is one asset in one wallet. Freeze and Withdrawing are reported by
// the Funding wallet only and are empty for Spot.
type Balance struct {
	Asset       string `json:"asset"`
	Free        string `json:"free"`
	Locked      string `json:"locked"`
	Freeze      string `json:"freeze,omitempty"`
	Withdrawing string `json:"withdrawing,omitempty"`
}

type Account struct {
	Balances []Balance `json:"balances"`
}

type Symbol struct {
	Symbol     string `json:"symbol"`
	Status     string `json:"status"`
	BaseAsset  string `json:"baseAsset"`
	QuoteAsset string `json:"quoteAsset"`
}

type ExchangeInfo struct {
	Symbols []Symbol `json:"symbols"`
}

type Ticker struct {
	Symbol string `json:"symbol"`
	Price  string `json:"price"`
}

// SpotAccount returns the non-zero Spot balances.
func (c *Client) SpotAccount(ctx context.Context) (Account, error) {
	var response Account
	err := c.call(ctx, "/api/v3/account", url.Values{"omitZeroBalances": {"true"}}, &response)
	return response, err
}

// FundingAssets returns the Funding wallet balances.
func (c *Client) FundingAssets(ctx context.Context) ([]Balance, error) {
	var response []Balance
	err := c.call(ctx, "/sapi/v1/asset/get-funding-asset", url.Values{"needBtcValuation": {"false"}}, &response)
	return response, err
}

// APIRestrictions fetches and evaluates the permissions of the API key itself.
func (c *Client) APIRestrictions(ctx context.Context) (KeyPermissions, error) {
	var raw map[string]json.RawMessage
	if err := c.call(ctx, "/sapi/v1/account/apiRestrictions", nil, &raw); err != nil {
		return KeyPermissions{}, err
	}
	return EvaluateRestrictions(raw), nil
}

// Symbols returns the currently trading Spot pairs.
func (c *Client) Symbols(ctx context.Context) (ExchangeInfo, error) {
	var response ExchangeInfo
	err := c.call(ctx, "/api/v3/exchangeInfo", url.Values{"symbolStatus": {"TRADING"}}, &response)
	return response, err
}

// Prices returns the last traded price of every Spot pair.
func (c *Client) Prices(ctx context.Context) ([]Ticker, error) {
	var response []Ticker
	err := c.call(ctx, "/api/v3/ticker/price", nil, &response)
	return response, err
}
