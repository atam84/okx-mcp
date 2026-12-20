package mcpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
const host = "192.168.1.25:9443"

func TestMobile(t *testing.T) {
	ex := newFake()
	h, err := MobileHandler(ex, "test", host, testToken)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, params string, mutate func(*http.Request)) *httptest.ResponseRecorder {
		body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
		req := httptest.NewRequest("POST", "https://"+host+"/mcp", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", "Bearer "+testToken)
		req.Header.Set("MCP-Protocol-Version", "2025-11-25")
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	for _, tc := range []struct {
		status int
		change func(*http.Request)
	}{
		{401, func(r *http.Request) { r.Header.Del("Authorization") }},
		{401, func(r *http.Request) { r.Header.Add("Authorization", "Bearer "+testToken) }},
		{401, func(r *http.Request) { r.Header.Set("Authorization", "Bearer invalid") }},
		{403, func(r *http.Request) { r.Host = "localhost" }},
		{403, func(r *http.Request) { r.Header.Set("Origin", "https://example.org") }},
		{403, func(r *http.Request) { r.TLS = nil }},
		{404, func(r *http.Request) { r.URL.RawQuery = "token=example" }},
		{405, func(r *http.Request) { r.Method = "GET" }},
		{413, func(r *http.Request) { r.ContentLength = 999999 }},
	} {
		rec := call("tools/list", "{}", tc.change)
		if rec.Code != tc.status || strings.Contains(rec.Body.String(), testToken) {
			t.Fatal(rec.Code, rec.Body)
		}
	}
	init := call("initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`, nil)
	if init.Code != 200 || !strings.Contains(init.Body.String(), "okx-public") {
		t.Fatal(init.Code, init.Body)
	}
	list := call("tools/list", "{}", nil)
	var result struct {
		Result struct{ Tools []struct{ Name string } }
	}
	if err := json.Unmarshal(list.Body.Bytes(), &result); err != nil || len(result.Result.Tools) != 4 {
		t.Fatal(err, list.Code, list.Body)
	}
	for _, tool := range result.Result.Tools {
		switch tool.Name {
		case "get_asset_price", "get_instrument", "get_open_interest", "get_funding_rate":
		default:
			t.Fatal(tool.Name)
		}
	}
	r := call("tools/call", `{"name":"get_asset_price","arguments":{"asset":"BTC"}}`, nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "100000") {
		t.Fatal(r.Code, r.Body)
	}
	for _, name := range []string{"place_order", "get_portfolio", "get_trade_history", "list_skills", "run_skill", "run_plugin", "list_plugins", "refresh_plugins", "get_plugin_help", "get_plugin_schema", "get_plugin_info"} {
		r := call("tools/call", `{"name":"`+name+`","arguments":{}}`, nil)
		if !strings.Contains(r.Body.String(), `"error"`) {
			t.Fatal(name, r.Body)
		}
	}
	if ex.callCount("AccountConfig") != 0 || ex.writes() != 0 {
		t.Fatal(ex.calls)
	}
}
func TestMobileDefaults(t *testing.T) {
	for _, addr := range []string{"", "0.0.0.0:8080", "[::]:8080", "8.8.8.8:443", "example.org:443", "127.0.0.1:0"} {
		if _, err := MobileHandler(newFake(), "test", addr, testToken); err == nil {
			t.Fatal(addr)
		}
	}
	for _, tok := range []string{"", "abc", strings.Repeat("f", 64)} {
		if _, err := MobileHandler(newFake(), "test", host, tok); err == nil {
			t.Fatal("bad token")
		}
	}
}
