package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRemoteMCP(t *testing.T) {
	envs := map[string]environment{
		"sit":    {ID: "sit", MCP: mcpPolicy{[]string{"all"}}},
		"idc":    {ID: "idc", MCP: mcpPolicy{[]string{"create"}}},
		"off":    {ID: "off", Writable: true},
		"reset":  {ID: "reset", Writable: true, MCP: mcpPolicy{[]string{"read", "reset"}}},
		"reader": {ID: "reader", Writable: true, MCP: mcpPolicy{[]string{"read"}}},
	}
	called := 0
	verify := func(_ context.Context, e environment) error {
		if e.AccessKey != "tester" || e.SecretKey != "fake-credential" {
			return errCredentials
		}
		return nil
	}
	run := func(_ context.Context, e environment, in map[string]string) (any, error) {
		called++
		if e.ID != in["environment"] || e.AccessKey != "tester" || e.SecretKey != "fake-credential" {
			return nil, errInput
		}
		return e.ID + "/" + in["action"], nil
	}
	handler := func(on bool) http.Handler {
		return consoleHandler(on, http.NotFoundHandler(), envs, make(chan struct{}, 1), verify, run)
	}
	h := handler(true)
	request := func(id, method, params string) *http.Request {
		r := httptest.NewRequest("POST", "http://console.test/mcp/"+id, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"`+method+`","params":`+params+`}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")

		r.Header.Set("X-Access-Key", "tester")
		r.Header.Set("X-Secret-Key", "fake-credential")
		return r
	}
	check := func(server http.Handler, r *http.Request, status int, want string) string {
		t.Helper()
		w := httptest.NewRecorder()
		server.ServeHTTP(w, r)
		b := w.Body.String()
		if w.Code != status || !strings.Contains(b, want) || strings.Contains(b, "fake-credential") || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Mcp-Session-Id") != "" {
			t.Fatalf("status=%d body=%.280s", w.Code, b)
		}
		return b
	}
	list := func(id string) *http.Request { return request(id, "tools/list", "{}") }
	check(handler(false), list("sit"), 404, "")
	for _, id := range []string{"bad", "off"} {
		check(h, list(id), 403, "")
	}
	check(h, list(""), 404, "")
	check(h, list("sit/extra"), 404, "")
	r := list("idc")
	r.Header.Set("X-Env", "sit")
	r.Header.Set("X-Environment-Id", "sit")
	if strings.Contains(check(h, r, 200, "topic-create"), "topic-delete") {
		t.Fatal("header overrode path")
	}
	r.URL.Path = "/mcp"
	check(h, r, 404, "")
	r = list("sit")
	r.Header.Set("Origin", "https://other.invalid")
	check(h, r, 403, "")
	r = list("sit")
	r.Header.Del("X-Secret-Key")
	check(h, r, 401, "")
	r = list("sit")
	r.Header.Set("X-Secret-Key", "bad")
	check(h, r, 401, "")
	check(h, request("idc", "initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"test","version":"1"}}`), 200, "rocketmq-console")
	check(h, list("sit"), 200, "topic-delete")
	b := check(h, list("idc"), 200, "topic-create")
	if strings.Count(b, "inputSchema") != 2 {
		t.Fatal("create must expose exactly two tools")
	}
	for _, s := range []string{"topic-delete", "user-create", "group-update", "acl-create"} {
		if strings.Contains(b, s) {
			t.Fatal(s)
		}
	}
	for _, id := range []string{"sit", "idc", "reader"} {
		if strings.Contains(check(h, list(id), 200, ""), `"name":"group-reset"`) {
			t.Fatalf("execution exposed to %s", id)
		}
	}
	check(h, list("reset"), 200, `"name":"group-reset"`)
	call := func(id, name, args string) *http.Request {
		return request(id, "tools/call", `{"name":"`+name+`","arguments":`+args+`}`)
	}
	check(h, call("idc", "topic-delete", `{"topic":"a","cluster":"c"}`), 200, "error")
	check(h, call("idc", "topic-create", `{"topic":"a","broker":"b","environment":"sit"}`), 200, "isError")
	check(h, call("idc", "group-create", `{"group":"a","broker":"b","action":"group-delete"}`), 200, "isError")
	resetArgs := `{"cluster":"c","group":"a","topic":"t","planId":"plan","confirmGroup":"a"}`
	for _, id := range []string{"sit", "idc", "reader"} {
		check(h, call(id, "group-reset", resetArgs), 200, "error")
	}
	if called != 0 {
		t.Fatal("unauthorized call reached broker")
	}
	check(h, call("idc", "topic-create", `{"topic":"a","broker":"b"}`), 200, "idc/topic-create")
	check(h, call("sit", "group-delete", `{"group":"a","broker":"b","removeOffset":"false"}`), 200, "sit/group-delete")
	check(h, call("reset", "group-reset", resetArgs), 200, "reset/group-reset")
	if called != 3 {
		t.Fatal(called)
	}
}

func TestToolPermissions(t *testing.T) {
	if (mcpPolicy{[]string{"ALL"}}).valid() {
		t.Fatal("unknown policy")
	}
	for _, spec := range consoleTools {
		if writes[spec.action] != (spec.grant != "read") {
			t.Fatal(spec.action)
		}
		if spec.grant == "create" && spec.action != "topic-create" && spec.action != "group-create" {
			t.Fatal(spec.action)
		}
	}
}
