package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var consoleVersion = "1.1.0"

type mcpConfig struct{ Enabled bool }
type mcpPolicy struct{ Permissions []string }

func (p mcpPolicy) valid() bool {
	for _, grant := range p.Permissions {
		switch grant {
		case "read", "create", "update", "delete", "admin", "reset", "all":
		default:
			return false
		}
	}
	return true
}

func (p mcpPolicy) allows(grant string) bool {
	return slices.Contains(p.Permissions, "all") || slices.Contains(p.Permissions, grant)
}

// Each tool has a fixed action and a closed set of string parameters matching operate.
type toolSpec struct{ action, grant, description, required, optional string }

func (spec toolSpec) allowed(env environment) bool {
	return env.MCP.allows(spec.grant) && (spec.grant != "reset" || env.Writable && env.MCP.allows("read"))
}

const groupOptions = "consumeEnable consumeMessageOrderly consumeFromMinEnable consumeBroadcastEnable notifyConsumerIdsChangedEnable retryMaxTimes consumeTimeoutMinute retryQueueNums brokerId whichBrokerWhenConsumeSlowly priorityFactor retryPolicy"

var consoleTools = []toolSpec{
	{"overview", "read", "查询指定集群或 Topic 的监控概览", "", "cluster topic"},
	{"clusters", "read", "查询集群与 Broker 地址", "", ""},
	{"broker", "read", "查询 Broker 运行信息和脱敏配置", "broker", ""},
	{"topics", "read", "列出 Topic 及类型", "", ""},
	{"topic-names", "read", "列出 Topic 名称，可按集群筛选", "", "cluster"},
	{"topic-route", "read", "查询 Topic 路由", "topic", ""},
	{"topic", "read", "查询指定 Broker 的 Topic 配置", "broker topic", ""},
	{"topic-create", "create", "新建 Topic，读写队列默认各 8，perm 默认 6", "broker topic", "readQueues writeQueues perm messageType queueType cleanupPolicy"},
	{"topic-update", "update", "修改 Topic 队列数或权限", "broker topic", "readQueues writeQueues perm"},
	{"topic-delete", "delete", "从指定集群删除 Topic", "cluster topic", ""},
	{"groups", "read", "列出消费组", "broker", ""},
	{"group", "read", "查询消费组配置、连接与消费进度", "broker group", ""},
	{"group-retry-topics", "read", "查询消费组重试和死信 Topic 的路由", "group", "topic"},
	{"group-reset-preview", "read", "预览离线消费组在指定集群和 Topic 的位点重置", "cluster group topic mode", "timestamp brokerName queue offset"},
	{"group-reset", "reset", "执行已预览的离线消费位点重置", "cluster group topic planId confirmGroup", ""},
	{"group-create", "create", "新建消费组", "broker group", groupOptions},
	{"group-update", "update", "修改消费组", "broker group", groupOptions},
	{"group-delete", "delete", "删除消费组，removeOffset 指定是否删除位点", "broker group removeOffset", ""},
	{"producers", "read", "列出生产者", "broker", ""},
	{"messages-key", "read", "按 Key 及时间查询消息", "topic key from to", ""},
	{"messages-id", "read", "按消息 ID 查询", "topic messageId", ""},
	{"messages-time", "read", "按队列和时间查询消息", "topic brokerName queue from to", "offset"},
	{"users", "read", "查询 ACL 用户", "broker", "filter"},
	{"acl", "read", "查看用户授权", "broker username", ""},
	{"user-create", "admin", "新建 ACL 用户", "broker username password type status", ""},
	{"user-update", "admin", "修改 ACL 用户", "broker username type status", "password"},
	{"user-delete", "admin", "删除 ACL 用户", "broker username confirmUsername", ""},
	{"acl-create", "admin", "新增 ACL 授权", "broker username actions resources decision", "sourceIps"},
	{"acl-update", "admin", "修改 ACL 授权", "broker username actions resources decision", "sourceIps"},
}

type mcpIdentity struct{}
type operationFunc func(context.Context, environment, map[string]string) (any, error)

func registerTool(server *mcp.Server, spec toolSpec, run operationFunc) {
	required := strings.Fields(spec.required)
	fields := map[string]any{}
	for _, key := range strings.Fields(spec.required + " " + spec.optional) {
		prop := map[string]any{"type": "string"}
		switch key {
		case "broker":
			prop["description"] = "主 Broker 地址 host:port，取自 clusters"
		case "from", "to", "timestamp":
			prop["format"] = "date-time"
		case "mode":
			prop["enum"] = strings.Fields("latest earliest time offset")
		case "sourceIps", "resources", "actions":
			prop["description"] = "多个值使用英文逗号分隔"
		case "messageType":
			prop["enum"] = strings.Fields("NORMAL FIFO DELAY TRANSACTION PRIORITY LITE MIXED")
		case "type":
			prop["enum"] = strings.Fields("Normal Super")
		case "status":
			prop["enum"] = strings.Fields("Enable Disable")
		case "decision":
			prop["enum"] = strings.Fields("Allow Deny")
		case "retryPolicy":
			prop["enum"] = strings.Fields("CUSTOMIZED EXPONENTIAL")
		case "queueType":
			prop["enum"] = strings.Fields("SimpleCQ BatchCQ")
		case "cleanupPolicy":
			prop["enum"] = strings.Fields("DELETE COMPACTION")
		case "consumeEnable", "consumeMessageOrderly", "consumeFromMinEnable", "consumeBroadcastEnable", "notifyConsumerIdsChangedEnable", "removeOffset":
			prop["enum"] = []string{"true", "false"}
		}
		fields[key] = prop
	}
	schema := map[string]any{"type": "object", "properties": fields, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	tool := &mcp.Tool{Name: spec.action, Description: spec.description, InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: spec.grant == "read"}}
	server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		env, ok := ctx.Value(mcpIdentity{}).(environment)
		if !ok || !spec.allowed(env) {
			return toolError("操作未授权"), nil
		}
		args := map[string]string{}
		if len(req.Params.Arguments) > 0 && (json.Unmarshal(req.Params.Arguments, &args) != nil || args == nil) {
			return toolError("参数必须是字符串字段组成的对象"), nil
		}
		for k, v := range args {
			if _, ok := fields[k]; !ok || strings.TrimSpace(v) == "" {
				return toolError("字段无效"), nil
			}
		}
		for _, k := range required {
			if args[k] == "" {
				return toolError("缺少 " + k), nil
			}
		}
		args["action"], args["environment"] = spec.action, env.ID
		value, err := run(ctx, env, args)
		if err != nil {
			if errors.Is(err, errInput) {
				return toolError("参数或目标无效"), nil
			}
			if errors.Is(err, brokerError(16)) || errors.Is(err, errCredentials) {
				return toolError("Broker 拒绝访问"), nil
			}
			var reason resetError
			if errors.As(err, &reason) {
				return toolError(reason.Error()), nil
			}
			return toolError("操作失败，请核对资源状态和权限"), nil
		}
		data, err := json.Marshal(value)
		if err != nil {
			return toolError("结果编码失败"), nil
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil
	})
}

func toolError(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

func singleHeader(r *http.Request, key string) string {
	values := r.Header.Values(key)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

func consoleHandler(enabled bool, web http.Handler, envs map[string]environment, slots chan struct{}, verify func(context.Context, environment) error, run operationFunc) http.Handler {
	root := http.NewServeMux()
	root.Handle("/", web)
	root.Handle("/mcp", http.NotFoundHandler())
	root.Handle("/mcp/", http.NotFoundHandler())
	if !enabled {
		return root
	}
	handlers := map[string]http.Handler{}
	for id, env := range envs {
		if len(env.MCP.Permissions) == 0 || !env.MCP.valid() {
			continue
		}
		server := mcp.NewServer(&mcp.Implementation{Name: "rocketmq-console", Version: consoleVersion}, nil)
		for _, spec := range consoleTools {
			if spec.allowed(env) {
				registerTool(server, spec, run)
			}
		}
		handlers[id] = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	}
	root.HandleFunc("/mcp/{env}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 {
			w.WriteHeader(403)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			w.WriteHeader(405)
			return
		}
		id := r.PathValue("env")
		if strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		handler := handlers[id]
		if handler == nil {
			w.WriteHeader(403)
			return
		}
		env := envs[id]
		env.AccessKey, env.SecretKey = singleHeader(r, "X-Access-Key"), singleHeader(r, "X-Secret-Key")
		if !validName(env.AccessKey) || env.SecretKey == "" {
			w.WriteHeader(401)
			return
		}
		r.Header.Del("X-Access-Key")
		r.Header.Del("X-Secret-Key")
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(429)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := verify(ctx, env); err != nil {
			switch {
			case errors.Is(err, errCredentials):
				w.WriteHeader(401)
			case errors.Is(err, brokerError(16)):
				w.WriteHeader(403)
			default:
				w.WriteHeader(502)
			}
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 65536)
		handler.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mcpIdentity{}, env)))
	})
	return root
}
