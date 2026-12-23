package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestConsoleLogout(t *testing.T) {
	store := newSessions(configuration{})
	h := store.handler(map[string]environment{"local": {ID: "local"}}, func(_ context.Context, e environment) error {
		if e.AccessKey != "demo" || e.SecretKey != "test" {
			return errCredentials
		}
		return nil
	}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := r.Context().Value(sessionKey{}).(environment)
		if e.ID != "local" || e.Writable || e.AccessKey != "demo" {
			t.Fatal("incorrect environment")
		}
		w.WriteHeader(200)
	}))
	call := func(method, path string, c *http.Cookie, want int) *http.Response {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(`{"environment":"local","username":"demo","password":"test"}`))
		r.Header.Set("X-Console-Request", "console")
		if c != nil {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		return w.Result()
	}
	call("GET", "/", nil, 303)
	call("GET", "/api/environments", nil, 401)
	c := call("POST", "/api/login", nil, 204).Cookies()[0]
	call("GET", "/api/environments", c, 200)
	call("POST", "/api/logout", c, 204)
	call("GET", "/api/environments", c, 401)
	call("GET", "/", c, 303)
}

func TestSessionLifetime(t *testing.T) {
	store := newSessions(configuration{})
	now := time.Now()
	for _, id := range []string{"idle", "active", "absolute"} {
		store.entries[id] = loginSession{last: now, expires: now.Add(store.lifetime)}
	}
	store.lookup("idle", false, now.Add(29*time.Minute))
	store.lookup("active", true, now.Add(29*time.Minute))
	if _, ok := store.lookup("idle", false, now.Add(30*time.Minute)); ok {
		t.Error("polling extended idle session")
	}
	if _, ok := store.lookup("active", false, now.Add(30*time.Minute)); !ok {
		t.Error("foreground request did not refresh")
	}
	for i := 1; i <= 71; i++ {
		store.lookup("absolute", true, now.Add(time.Duration(i)*10*time.Minute))
	}
	if _, ok := store.lookup("absolute", true, now.Add(12*time.Hour)); ok {
		t.Error("session lifetime exceeded")
	}
}

func TestLanguageCookieDoesNotGrantAccess(t *testing.T) {
	store := newSessions(configuration{})
	h := store.handler(nil, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for path, want := range map[string]int{"/i18n.js": 200, "/app.js": 303, "/api/environments": 401} {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "rmq_lang", Value: "zh-CN"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("%s got %d, want %d", path, w.Code, want)
		}
	}
}
