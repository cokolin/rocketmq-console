package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web/*
var assets embed.FS

type environment struct {
	ID          string
	Label       string
	Nameservers string
	AccessKey   string
	SecretKey   string
	Writable    bool
}

type configuration struct {
	BindAddress  string
	Port         int
	Username     string
	Password     string
	Environments []environment
}

var writes = map[string]bool{
	"topic-create": true, "topic-update": true, "topic-delete": true,
	"group-create": true, "group-update": true, "group-delete": true,
	"user-create": true, "user-update": true, "acl-create": true, "acl-update": true,
}

func main() {
	file := flag.String("config", "/app/config.json", "configuration file")
	flag.Parse()
	data, err := os.ReadFile(*file)
	if err != nil {
		log.Fatal("读取配置文件失败")
	}
	var cfg configuration
	if json.Unmarshal(data, &cfg) != nil || cfg.Port < 1 || cfg.Port > 65535 ||
		!configured(cfg.BindAddress) || !configured(cfg.Username) || strings.Contains(cfg.Username, ":") ||
		!configured(cfg.Password) || len(cfg.Environments) == 0 {
		log.Fatal("Web 配置不完整")
	}
	envs := make(map[string]environment)
	public := make([]map[string]any, 0, len(cfg.Environments))
	for _, env := range cfg.Environments {
		if !configured(env.ID) || !configured(env.Label) || !configured(env.Nameservers) ||
			!configured(env.AccessKey) || !configured(env.SecretKey) || envs[env.ID].ID != "" {
			log.Fatal("请核对环境名称、NameServer 和 ACL 配置")
		}
		for _, addr := range addresses(env.Nameservers) {
			if _, _, err := net.SplitHostPort(addr); err != nil {
				log.Fatal("NameServer 地址格式无效")
			}
		}
		envs[env.ID] = env
		public = append(public, map[string]any{"id": env.ID, "label": env.Label, "writable": env.Writable})
	}
	files, _ := fs.Sub(assets, "web")
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/environments", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, public)
	})
	slots := make(chan struct{}, 4)
	mux.HandleFunc("POST /api/operation", func(w http.ResponseWriter, r *http.Request) {
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if r.Header.Get("X-Console-Request") != "console" || media != "application/json" {
			respond(w, 403, map[string]string{"error": "请求来源或格式无效"})
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		var input map[string]string
		decoder := json.NewDecoder(r.Body)
		if err := decoder.Decode(&input); err != nil || !configured(input["action"]) {
			respond(w, 400, map[string]string{"error": "参数无效"})
			return
		}
		env, ok := envs[input["environment"]]
		if !ok {
			respond(w, 400, map[string]string{"error": "环境不存在"})
			return
		}
		if writes[input["action"]] && !env.Writable {
			respond(w, 403, map[string]string{"error": "该环境为只读"})
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			respond(w, 429, map[string]string{"error": "请求较多，请稍后重试"})
			return
		}
		result, err := operate(r.Context(), env, input)
		if err != nil {
			status := 502
			if errors.Is(err, errInput) {
				status = 400
			}
			respond(w, status, map[string]string{"error": err.Error()})
			return
		}
		respond(w, 200, result)
	})
	addr := net.JoinHostPort(cfg.BindAddress, strconv.Itoa(cfg.Port))
	server := &http.Server{Addr: addr, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 65 * time.Second, IdleTimeout: 30 * time.Second, Handler: authenticated(cfg.Username, cfg.Password, mux)}
	log.Printf("RocketMQ console listening on %s", addr)
	log.Fatal(server.ListenAndServe())
}

func configured(value string) bool {
	return strings.TrimSpace(value) != "" && !strings.HasPrefix(value, "REPLACE_WITH_")
}

func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func addresses(list string) []string {
	return strings.FieldsFunc(list, func(ch rune) bool { return ch == ',' || ch == ';' || ch == ' ' })
}

func authenticated(username, password string, next http.Handler) http.Handler {
	const cookieName = "rocketmq_console"
	var mu sync.Mutex
	sessions := make(map[string]time.Time)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		switch r.URL.Path {
		case "/login.html", "/login.js", "/style.css":
			next.ServeHTTP(w, r)
			return
		case "/api/login", "/api/logout":
			if r.Method != http.MethodPost || r.Header.Get("X-Console-Request") != "console" {
				respond(w, 403, map[string]string{"error": "请求来源或格式无效"})
				return
			}
		}
		cookie := &http.Cookie{Name: cookieName, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil}
		var id string
		if c, err := r.Cookie(cookieName); err == nil {
			id = c.Value
		}
		switch r.URL.Path {
		case "/api/login":
			var input struct{ Username, Password string }
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&input) != nil ||
				subtle.ConstantTimeCompare([]byte(input.Username), []byte(username))&subtle.ConstantTimeCompare([]byte(input.Password), []byte(password)) != 1 {
				respond(w, 401, map[string]string{"error": "用户名或密码不正确"})
				return
			}
			cookie.Value = rand.Text()
			mu.Lock()
			delete(sessions, id)
			now := time.Now()
			for key, expiry := range sessions {
				if !expiry.After(now) {
					delete(sessions, key)
				}
			}
			sessions[cookie.Value] = now.Add(12 * time.Hour)
			mu.Unlock()
			http.SetCookie(w, cookie)
			w.WriteHeader(http.StatusNoContent)
			return
		case "/api/logout":
			mu.Lock()
			delete(sessions, id)
			mu.Unlock()
			cookie.MaxAge = -1
			http.SetCookie(w, cookie)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mu.Lock()
		valid := sessions[id].After(time.Now())
		mu.Unlock()
		if !valid {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				respond(w, 401, map[string]string{"error": "请重新登录"})
			} else {
				http.Redirect(w, r, "/login.html", http.StatusSeeOther)
			}
			return
		}
		next.ServeHTTP(w, r)
	})
}
