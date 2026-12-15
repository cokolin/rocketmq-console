package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsoleLogout(t *testing.T) {
	h := authenticated("demo", "test", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	call := func(method, path string, c *http.Cookie, want int) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(`{"username":"demo","password":"test"}`))
		r.Header.Set("X-Console-Request", "console")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d, want %d", path, w.Code, want)
		}
		return w.Result()
	}
	call("GET", "/", nil, 303)
	call("GET", "/api/environments", nil, 401)
	cookie := call("POST", "/api/login", nil, 204).Cookies()[0]
	call("GET", "/api/environments", cookie, 200)
	call("POST", "/api/logout", cookie, 204)
	call("GET", "/api/environments", cookie, 401)
	call("GET", "/", cookie, 303)
}
