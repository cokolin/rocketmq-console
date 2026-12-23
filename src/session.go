package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

const cookieName = "rocketmq_console"

type sessionKey struct{}

type loginSession struct {
	env           environment
	last, expires time.Time
}

type sessionStore struct {
	mu             sync.Mutex
	entries        map[string]loginSession
	idle, lifetime time.Duration
}

func newSessions(cfg configuration) *sessionStore {
	idle, life := cfg.SessionIdleTimeoutMinutes, cfg.SessionMaxLifetimeHours
	if idle == 0 {
		idle = 30
	}
	if life == 0 {
		life = 12
	}
	return &sessionStore{entries: make(map[string]loginSession), idle: time.Duration(idle) * time.Minute, lifetime: time.Duration(life) * time.Hour}
}

func (s *sessionStore) expired(entry loginSession, now time.Time) bool {
	return !now.Before(entry.expires) || now.Sub(entry.last) >= s.idle
}

func (s *sessionStore) clean() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for now := range ticker.C {
		s.mu.Lock()
		for id, e := range s.entries {
			if s.expired(e, now) {
				delete(s.entries, id)
			}
		}
		s.mu.Unlock()
	}
}

func token(r *http.Request) string {
	if c, err := r.Cookie(cookieName); err == nil {
		return c.Value
	}
	return ""
}

func cookie(r *http.Request) *http.Cookie {
	return &http.Cookie{Name: cookieName, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil}
}

func (s *sessionStore) logout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	delete(s.entries, token(r))
	s.mu.Unlock()
	c := cookie(r)
	c.MaxAge = -1
	http.SetCookie(w, c)
}

func (s *sessionStore) lookup(id string, touch bool, now time.Time) (environment, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok || s.expired(e, now) {
		delete(s.entries, id)
		return environment{}, false
	}
	if touch {
		e.last = now
		s.entries[id] = e
	}
	return e.env, true
}

func (s *sessionStore) handler(envs map[string]environment, verify func(context.Context, environment) error, next http.Handler) http.Handler {
	slots := make(chan struct{}, 4)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		switch r.URL.Path {
		case "/login.html", "/login.js", "/i18n.js", "/style.css", "/api/login-options":
			next.ServeHTTP(w, r)
			return
		case "/api/login", "/api/logout":
			if r.Method != http.MethodPost || r.Header.Get("X-Console-Request") != "console" {
				respond(w, 403, map[string]string{"error": "请求来源或格式无效"})
				return
			}
			if r.URL.Path == "/api/logout" {
				s.logout(w, r)
				w.WriteHeader(204)
				return
			}
			var input struct{ Environment, Username, Password string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&input) != nil || !validName(input.Username) || input.Password == "" {
				respond(w, 400, map[string]string{"error": "请填写 ACL 用户名和密码"})
				return
			}
			env, ok := envs[input.Environment]
			if !ok {
				respond(w, 400, map[string]string{"error": "请选择有效环境"})
				return
			}
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				respond(w, 429, map[string]string{"error": "登录繁忙，请稍后重试"})
				return
			}
			env.AccessKey, env.SecretKey = input.Username, input.Password
			ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
			defer cancel()
			if err := verify(ctx, env); err != nil {
				status := 502
				if errors.Is(err, errCredentials) {
					status = 401
				}
				if errors.Is(err, brokerError(16)) {
					status = 403
				}
				respond(w, status, map[string]string{"error": err.Error()})
				return
			}
			c := cookie(r)
			c.Value = rand.Text()
			now := time.Now()
			s.mu.Lock()
			delete(s.entries, token(r))
			s.entries[c.Value] = loginSession{env, now, now.Add(s.lifetime)}
			s.mu.Unlock()
			http.SetCookie(w, c)
			w.WriteHeader(204)
			return
		}
		touch := r.URL.Path == "/api/operation" && r.Header.Get("X-Console-Request") == "console" && r.Header.Get("X-Console-Background") != "1"
		env, ok := s.lookup(token(r), touch, time.Now())
		if !ok {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				respond(w, 401, map[string]string{"error": "请重新登录"})
			} else {
				http.Redirect(w, r, "/login.html", http.StatusSeeOther)
			}
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionKey{}, env)))
	})
}
