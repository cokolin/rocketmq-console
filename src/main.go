package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log"
	"maps"
	"mime"
	"net"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

//go:embed web/*
var assets embed.FS

type environment struct {
	ID          string `toml:"-"`
	Label       string
	Nameservers string
	AccessKey   string `json:"-" toml:"-"`
	SecretKey   string `json:"-" toml:"-"`
	Writable    bool
	MCP         mcpPolicy
}

type configuration struct {
	MCP                       mcpConfig
	BindAddress               string
	Port                      int
	SessionIdleTimeoutMinutes int
	SessionMaxLifetimeHours   int
	Envs                      map[string]environment
}

var environmentID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

var writes = map[string]bool{
	"topic-create": true, "topic-update": true, "topic-delete": true,
	"group-create": true, "group-update": true, "group-delete": true, "group-reset": true,
	"user-create": true, "user-update": true, "user-delete": true, "acl-create": true, "acl-update": true,
}

func main() {
	file := flag.String("config", "/app/config.toml", "configuration file")
	flag.Parse()
	data, err := os.ReadFile(*file)
	if err != nil {
		log.Fatal("读取配置文件失败")
	}
	var cfg configuration
	if toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(&cfg) != nil || cfg.Port < 1 || cfg.Port > 65535 ||
		!configured(cfg.BindAddress) || len(cfg.Envs) == 0 || cfg.SessionIdleTimeoutMinutes < 0 || cfg.SessionIdleTimeoutMinutes > 525600 || cfg.SessionMaxLifetimeHours < 0 || cfg.SessionMaxLifetimeHours > 8760 {
		log.Fatal("Web 配置不完整")
	}
	envs := make(map[string]environment)
	public := make([]map[string]any, 0, len(cfg.Envs))
	ids := slices.Sorted(maps.Keys(cfg.Envs))
	if i := slices.Index(ids, "sit"); i > 0 {
		copy(ids[1:i+1], ids[:i])
		ids[0] = "sit"
	}
	for _, id := range ids {
		env := cfg.Envs[id]
		env.ID = id
		if !env.MCP.valid() || !configured(env.ID) || !configured(env.Label) || len(addresses(env.Nameservers)) == 0 ||
			!environmentID.MatchString(id) {
			log.Fatal("请核对环境名称、NameServer 配置")
		}
		for _, addr := range addresses(env.Nameservers) {
			if _, _, err := net.SplitHostPort(addr); err != nil {
				log.Fatal("NameServer 地址格式无效")
			}
		}
		envs[env.ID] = env
		public = append(public, map[string]any{"id": env.ID, "label": env.Label})
	}
	sessions := newSessions(cfg)
	go sessions.clean()
	files, _ := fs.Sub(assets, "web")
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(files))
	mux.HandleFunc("GET /api/login-options", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, public)
	})
	mux.HandleFunc("GET /api/environments", func(w http.ResponseWriter, r *http.Request) {
		env := r.Context().Value(sessionKey{}).(environment)
		respond(w, 200, []any{map[string]any{"id": env.ID, "label": env.Label, "username": env.AccessKey, "writable": env.Writable}})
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
		env := r.Context().Value(sessionKey{}).(environment)
		if input["environment"] != env.ID {
			respond(w, 400, map[string]string{"error": "环境不存在"})
			return
		}
		if writes[input["action"]] && !env.Writable {
			if input["action"] == "group-reset" {
				auditReset(env.AccessKey, resetScope{env.ID, input["cluster"], input["group"], input["topic"]}, "denied", nil)
			}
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
			if errors.Is(err, errCredentials) {
				sessions.logout(w, r)
				status = 401
			}
			if errors.Is(err, brokerError(16)) {
				status = 403
			}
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
		WriteTimeout: 65 * time.Second, IdleTimeout: 30 * time.Second, Handler: consoleHandler(cfg.MCP.Enabled, sessions.handler(envs, verifyBroker, mux), envs, slots, verifyBroker, operate)}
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
