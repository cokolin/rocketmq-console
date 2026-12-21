package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	resetRequest   = 222
	notOnline      = brokerError(206)
	resetLifetime  = 2 * time.Minute
	maxResetQueues = 256
)

type resetError string

func (e resetError) Error() string { return string(e) }

var resetResource = regexp.MustCompile(`^[a-zA-Z0-9_%|.-]{1,255}$`)

type resetScope struct {
	Environment string `json:"environment"`
	Cluster     string `json:"cluster"`
	Group       string `json:"group"`
	Topic       string `json:"topic"`
}

type resetQueue struct {
	Broker       string `json:"broker"`
	Queue        int    `json:"queue"`
	Current      *int64 `json:"current,string"`
	Min          int64  `json:"min,string"`
	Max          int64  `json:"max,string"`
	Target       int64  `json:"target,string"`
	Skip         *int64 `json:"skip,string"`
	Replay       *int64 `json:"replay,string"`
	LastStoredAt int64  `json:"lastStoredAt,omitempty"`
}

type resetPlan struct {
	resetScope
	ID      string       `json:"planId,omitempty"`
	Mode    string       `json:"mode"`
	Expires time.Time    `json:"expiresAt"`
	Queues  []resetQueue `json:"queues"`
	Notes   []string     `json:"notes"`
	actor   string
	members map[string]string
	targets map[string]int
}

type resetResult struct {
	resetQueue
	Status   string `json:"status"`
	Observed *int64 `json:"observed,string"`
	Error    string `json:"error,omitempty"`
}

var resetPlans = struct {
	sync.Mutex
	pending map[string]resetPlan
	running map[resetScope]bool
}{pending: map[string]resetPlan{}, running: map[resetScope]bool{}}

type resetRPC func(address string, code int, fields map[string]string) (reply, error)

func resetGroup(ctx context.Context, env environment, input map[string]string) (any, error) {
	scope := resetScope{env.ID, input["cluster"], input["group"], input["topic"]}
	execute := input["action"] == "group-reset"
	if execute && !env.Writable {
		auditReset(env.AccessKey, scope, "denied", nil)
		return nil, brokerError(16)
	}
	if !resetResource.MatchString(scope.Topic) || !resetResource.MatchString(scope.Group) || !validName(scope.Cluster) || isSystemGroup(scope.Group) {
		return nil, errInput
	}
	if execute {
		results, err := executeReset(ctx, env, scope, input)
		if err != nil {
			auditReset(env.AccessKey, scope, "rejected", nil)
		}
		return results, err
	}
	state, route, err := resetTopology(ctx, env, scope)
	if err != nil {
		return nil, err
	}
	rpc := func(address string, code int, fields map[string]string) (reply, error) {
		return invoke(ctx, env, address, code, fields, nil)
	}
	scan, err := inspectReset(scope, state, route, rpc)
	if err != nil {
		return nil, err
	}
	plan, err := previewReset(scope, scan, input, rpc)
	if err != nil {
		return nil, err
	}
	if env.Writable {
		plan.actor = env.AccessKey
		plan.ID = rand.Text()
		if err := saveResetPlan(plan); err != nil {
			return nil, err
		}
	}
	return plan, nil
}

type resetRoute struct {
	topicRoute
	TopicQueueMappingByBroker map[string]json.RawMessage
}

func resetTopology(ctx context.Context, env environment, scope resetScope) (topology, resetRoute, error) {
	state, err := env.topology(ctx)
	if err != nil {
		return state, resetRoute{}, err
	}
	if len(state.ClusterAddrTable[scope.Cluster]) == 0 || isSystemTopic(scope.Topic, state) {
		return state, resetRoute{}, errInput
	}
	res, err := env.nameserver(ctx, 105, map[string]string{"topic": scope.Topic})
	var route resetRoute
	if err == nil {
		err = json.Unmarshal(res.body, &route)
	}
	return state, route, err
}

type resetScan struct {
	members map[string]string
	targets map[string]int
	bounds  map[string]map[int]queueBounds
}

type queueBounds struct {
	MinOffset           *int64
	MaxOffset           *int64
	LastUpdateTimestamp int64
}

type resetQueueKey struct {
	Topic, BrokerName string
	QueueID           *int
}

func inspectReset(scope resetScope, state topology, route resetRoute, rpc resetRPC) (resetScan, error) {
	scan := resetScan{map[string]string{}, map[string]int{}, map[string]map[int]queueBounds{}}
	if len(route.TopicQueueMappingByBroker) > 0 {
		return scan, resetError("当前不支持静态映射 Topic 的位点重置")
	}
	for name, b := range state.BrokerAddrTable {
		if b.Cluster == scope.Cluster {
			if b.BrokerAddrs["0"] == "" {
				return scan, resetError("集群存在无主节点的 Broker，无法确认消费组离线")
			}
			scan.members[name] = b.BrokerAddrs["0"]
		}
	}
	if len(scan.members) == 0 || len(scan.members) != len(state.ClusterAddrTable[scope.Cluster]) {
		return scan, errInput
	}
	for _, name := range state.ClusterAddrTable[scope.Cluster] {
		if scan.members[name] == "" {
			return scan, errInput
		}
	}
	routeBrokers := map[string]string{}
	for _, b := range route.BrokerDatas {
		routeBrokers[b.Name] = b.BrokerAddrs["0"]
	}
	count := 0
	for _, q := range route.QueueDatas {
		if scan.members[q.BrokerName] == "" {
			if _, ok := state.BrokerAddrTable[q.BrokerName]; !ok {
				return scan, resetError("Topic 路由与集群拓扑不一致")
			}
			continue
		}
		if routeBrokers[q.BrokerName] != scan.members[q.BrokerName] || q.ReadQueueNums <= 0 || scan.targets[q.BrokerName] != 0 {
			return scan, resetError("Topic 路由与集群拓扑不一致，或 Broker 没有可读队列")
		}
		count += q.ReadQueueNums
		if count > maxResetQueues {
			return scan, resetError("Topic 可读队列超过单次重置上限 256")
		}
		scan.targets[q.BrokerName] = q.ReadQueueNums
	}
	if count == 0 {
		return scan, resetError("所选集群没有此 Topic 的可读队列")
	}

	for _, name := range slices.Sorted(maps.Keys(scan.members)) {
		if err := checkOffline(scope.Group, scan.members[name], rpc); err != nil {
			return scan, fmt.Errorf("Broker %s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(scan.targets)) {
		addr := scan.members[name]
		if err := resetBrokerReady(scope, addr, scan.targets[name], rpc); err != nil {
			return scan, fmt.Errorf("Broker %s: %w", name, err)
		}
		res, err := rpc(addr, 202, map[string]string{"topic": scope.Topic})
		if err != nil {
			return scan, err
		}
		var stats struct{ OffsetTable map[string]queueBounds }
		if err := json.Unmarshal(res.body, &stats); err != nil {
			return scan, resetError("无法解析 Topic 队列范围")
		}
		scan.bounds[name] = map[int]queueBounds{}
		for key, bounds := range stats.OffsetTable {
			var queue resetQueueKey
			if err := json.Unmarshal([]byte(key), &queue); err != nil || queue.Topic != scope.Topic || queue.BrokerName != name || queue.QueueID == nil {
				return scan, resetError("Broker 返回的队列不属于所选 Topic")
			}
			id := *queue.QueueID
			if id < 0 || id >= scan.targets[name] {
				continue
			}
			if _, exists := scan.bounds[name][id]; exists || bounds.MinOffset == nil || bounds.MaxOffset == nil || *bounds.MinOffset < 0 || *bounds.MaxOffset < *bounds.MinOffset {
				return scan, resetError("Broker 返回了无效或重复的队列范围")
			}
			scan.bounds[name][id] = bounds
		}
		if len(scan.bounds[name]) != scan.targets[name] {
			return scan, resetError("Broker 返回的队列范围不完整")
		}
	}
	return scan, nil
}

func checkOffline(group, address string, rpc resetRPC) error {
	_, err := rpc(address, 203, map[string]string{"consumerGroup": group})
	if errors.Is(err, notOnline) {
		return nil
	}
	if err == nil {
		return resetError("检测到消费者连接或注册信息，请停止客户端并等待 Broker 确认离线")
	}
	return err
}

func resetBrokerReady(scope resetScope, addr string, queueCount int, rpc resetRPC) error {
	res, err := rpc(addr, 26, nil)
	if err != nil {
		return err
	}
	config := safeBrokerConfig(string(res.body))
	if config["useServerSideResetOffset"] != "true" || config["brokerRole"] == "SLAVE" {
		return resetError("主 Broker 必须启用 useServerSideResetOffset")
	}
	res, err = rpc(addr, 28, nil)
	if err != nil {
		return err
	}
	var info struct{ Table map[string]string }
	if json.Unmarshal(res.body, &info) != nil {
		return resetError("无法核实 Broker 版本")
	}
	version := info.Table["brokerVersionDesc"]
	if version != "V5_5_1" && version != "5.5.1" {
		return resetError("当前重置仅支持已核实协议的 RocketMQ 5.5.1")
	}
	res, err = rpc(addr, 351, map[string]string{"topic": scope.Topic, "lo": "true"})
	if err != nil {
		return err
	}
	type topicConfig struct {
		Attributes    map[string]string
		TopicName     string
		ReadQueueNums int
	}
	var infoTopic struct {
		topicConfig
		TopicConfig   *topicConfig
		MappingDetail json.RawMessage
	}
	if json.Unmarshal(res.body, &infoTopic) != nil {
		return resetError("无法核实 Topic 配置")
	}
	topic := infoTopic.topicConfig
	if infoTopic.TopicConfig != nil {
		topic = *infoTopic.TopicConfig
	}
	if topic.ReadQueueNums != queueCount {
		return resetError("NameServer 与主 Broker 的可读队列数不一致，请等待路由更新")
	}
	if topic.TopicName != scope.Topic || (len(infoTopic.MappingDetail) > 0 && string(infoTopic.MappingDetail) != "null") ||
		strings.EqualFold(topic.Attributes["message.type"], "LITE") || strings.EqualFold(topic.Attributes["cleanup.policy"], "COMPACTION") {
		return resetError("无法确认普通队列布局，或 Topic 使用了 Lite／压缩队列")
	}
	res, err = rpc(addr, 201, nil)
	if err != nil {
		return err
	}
	var groups struct{ SubscriptionGroupTable map[string]json.RawMessage }
	if json.Unmarshal(res.body, &groups) != nil || groups.SubscriptionGroupTable[scope.Group] == nil {
		return resetError("Broker 未找到已配置的目标消费组")
	}
	return nil
}

func offsetField(res reply) (int64, error) {
	value, err := strconv.ParseInt(res.ExtFields["offset"], 10, 64)
	if err != nil || value < 0 {
		return 0, resetError("Broker 未返回有效位点")
	}
	return value, nil
}

func readResetOffset(scope resetScope, addr string, queue int, rpc resetRPC) (*int64, error) {
	// Preserve missing offsets instead of accepting the Broker's optional default of zero.
	res, err := rpc(addr, 14, map[string]string{"topic": scope.Topic, "consumerGroup": scope.Group, "queueId": strconv.Itoa(queue), "setZeroIfNotFound": "false"})
	if errors.Is(err, brokerError(22)) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	offset, err := offsetField(res)
	return &offset, err
}

func previewReset(scope resetScope, scan resetScan, input map[string]string, rpc resetRPC) (resetPlan, error) {
	mode := input["mode"]
	plan := resetPlan{resetScope: scope, Mode: mode, members: scan.members, targets: scan.targets}
	plan.Notes = []string{
		"保持消费组离线直到回读完成。Broker 的连接状态只是快照，无法锁定客户端或 Proxy。",
		"最新位点以本次预览为准，预览后新写入的消息可继续消费。跳过和重放为可用队列位点差估算。",
		"重试、死信、在途 POP 确认状态及重启后的持久化未验证。已生成的重试消息仍可能投递。",
	}
	var timestamp int64
	var singleOffset int64
	var singleQueue int
	var err error
	switch mode {
	case "latest", "earliest":
	case "time":
		t, parseErr := time.Parse(time.RFC3339Nano, input["timestamp"])
		if parseErr != nil || t.UnixMilli() < 0 {
			return plan, errInput
		}
		timestamp = t.UnixMilli()
	case "offset":
		singleQueue, err = strconv.Atoi(input["queue"])
		if err != nil || singleQueue < 0 || singleQueue >= scan.targets[input["brokerName"]] {
			return plan, errInput
		}
		singleOffset, err = strconv.ParseInt(input["offset"], 10, 64)
		if err != nil || singleOffset < 0 {
			return plan, errInput
		}
	default:
		return plan, errInput
	}
	if (mode != "time" && input["timestamp"] != "") || (mode != "offset" && (input["brokerName"] != "" || input["queue"] != "" || input["offset"] != "")) {
		return plan, errInput
	}
	for _, name := range slices.Sorted(maps.Keys(scan.targets)) {
		for id := range scan.targets[name] {
			if mode == "offset" && (name != input["brokerName"] || id != singleQueue) {
				continue
			}
			b := scan.bounds[name][id]
			q := resetQueue{Broker: name, Queue: id, Min: *b.MinOffset, Max: *b.MaxOffset, LastStoredAt: b.LastUpdateTimestamp}
			q.Target = q.Max
			addr := scan.members[name]
			switch mode {
			case "offset":
				q.Target = singleOffset
			case "earliest":
				q.Target = q.Min
			case "time":
				if q.Min < q.Max && (q.LastStoredAt <= 0 || timestamp <= q.LastStoredAt) {
					res, err := rpc(addr, 29, map[string]string{"topic": scope.Topic, "queueId": strconv.Itoa(id), "timestamp": strconv.FormatInt(timestamp, 10), "boundaryType": "LOWER"})
					if err != nil {
						return plan, err
					}
					target, err := offsetField(res)
					if err != nil {
						return plan, err
					}
					q.Target = max(q.Min, min(q.Max, target))
				}
			}
			if q.Target < q.Min || q.Target > q.Max {
				return plan, resetError("指定位点不在队列可用范围内")
			}
			q.Current, err = readResetOffset(scope, addr, id, rpc)
			if err != nil {
				return plan, err
			}
			if q.Current != nil {
				current := max(q.Min, min(q.Max, *q.Current))
				skip, replay := max(0, q.Target-current), max(0, current-q.Target)
				q.Skip, q.Replay = &skip, &replay
			}
			plan.Queues = append(plan.Queues, q)
		}
	}
	plan.Expires = time.Now().Add(resetLifetime)
	return plan, nil
}

func saveResetPlan(plan resetPlan) error {
	resetPlans.Lock()
	defer resetPlans.Unlock()
	now := time.Now()
	for key, p := range resetPlans.pending {
		if !p.Expires.After(now) {
			delete(resetPlans.pending, key)
		}
	}
	if len(resetPlans.pending) >= 128 {
		return resetError("待确认预览过多，请稍后重试")
	}
	resetPlans.pending[plan.ID] = plan
	return nil
}

func takeResetPlan(scope resetScope, actor string, input map[string]string) (resetPlan, error) {
	resetPlans.Lock()
	defer resetPlans.Unlock()
	id := input["planId"]
	plan, ok := resetPlans.pending[id]
	if !ok || !plan.Expires.After(time.Now()) || plan.resetScope != scope || plan.actor != actor || input["confirmGroup"] != scope.Group {
		return resetPlan{}, resetError("预览已过期、范围不匹配或确认组名有误，请重新预览")
	}
	if resetPlans.running[scope] {
		return resetPlan{}, resetError("该消费组与 Topic 已有重置执行中")
	}
	delete(resetPlans.pending, id)
	resetPlans.running[scope] = true
	return plan, nil
}

func executeReset(ctx context.Context, env environment, scope resetScope, input map[string]string) (any, error) {
	plan, err := takeResetPlan(scope, env.AccessKey, input)
	if err != nil {
		return nil, err
	}
	defer func() {
		resetPlans.Lock()
		delete(resetPlans.running, scope)
		resetPlans.Unlock()
	}()
	state, route, err := resetTopology(ctx, env, scope)
	if err != nil {
		return nil, err
	}
	rpc := func(address string, code int, fields map[string]string) (reply, error) {
		return invoke(ctx, env, address, code, fields, nil)
	}
	scan, err := inspectReset(scope, state, route, rpc)
	if err != nil {
		return nil, err
	}
	if err := validateReset(plan, scan, rpc); err != nil {
		return nil, err
	}
	if !plan.Expires.After(time.Now()) || ctx.Err() != nil {
		return nil, resetError("预览已过期或请求已取消，请重新预览")
	}
	auditReset(env.AccessKey, scope, "started", nil)
	// Preserve per-queue outcomes even if credentials expire after a write.
	writeContext := context.WithValue(ctx, authCancelKey{}, false)
	results := applyReset(plan, func(address string, code int, fields map[string]string) (reply, error) {
		if err := writeContext.Err(); err != nil {
			return reply{}, err
		}
		return invoke(writeContext, env, address, code, fields, nil)
	})
	auditReset(env.AccessKey, scope, "finished", results)
	return struct {
		resetScope
		Queues []resetResult `json:"queues"`
		Notes  []string      `json:"notes"`
	}{scope, results, plan.Notes}, nil
}

func validateReset(plan resetPlan, scan resetScan, rpc resetRPC) error {
	if !maps.Equal(plan.members, scan.members) || !maps.Equal(plan.targets, scan.targets) {
		return resetError("Broker 或队列布局已变化，请重新预览")
	}
	for _, q := range plan.Queues {
		b := scan.bounds[q.Broker][q.Queue]
		if q.Target < *b.MinOffset || q.Target > *b.MaxOffset || *b.MaxOffset < q.Max {
			return resetError("队列可用范围已变化，请重新预览")
		}
		current, err := readResetOffset(plan.resetScope, scan.members[q.Broker], q.Queue, rpc)
		if err != nil {
			return err
		}
		if (q.Current == nil) != (current == nil) || (current != nil && *current != *q.Current) {
			return resetError("消费位点已变化，请保持组离线并重新预览")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(scan.members)) {
		if err := checkOffline(plan.Group, scan.members[name], rpc); err != nil {
			return err
		}
	}
	return nil
}

func applyReset(plan resetPlan, rpc resetRPC) []resetResult {
	results := make([]resetResult, 0, len(plan.Queues))
	stop := false
	for _, q := range plan.Queues {
		out := resetResult{resetQueue: q, Status: "not_attempted"}
		if !stop {
			addr := plan.members[q.Broker]
			// Explicit queueId and offset freeze the confirmed preview. The server-side
			// path updates the committed position and the pending POP reset together.
			reply, err := rpc(addr, resetRequest, map[string]string{
				"topic": plan.Topic, "group": plan.Group, "queueId": strconv.Itoa(q.Queue),
				"offset": strconv.FormatInt(q.Target, 10), "timestamp": "0", "isForce": "true",
			})
			observed, readErr := readResetOffset(plan.resetScope, addr, q.Queue, rpc)
			out.Observed = observed
			switch {
			case err != nil:
				out.Status, out.Error = "unverified", err.Error()
				var code brokerError
				if errors.As(err, &code) && code == brokerError(16) {
					out.Status = "denied"
				}
			case readErr != nil:
				out.Status, out.Error = "unverified", readErr.Error()
			case !resetAcknowledged(reply.body, plan.Topic, q):
				out.Status, out.Error = "unverified", "Broker 未返回与预览一致的队列重置回执"
			case observed == nil || *observed != q.Target:
				out.Status = "mismatch"
			default:
				out.Status = "verified"
			}
			stop = out.Status != "verified"
		}
		results = append(results, out)
	}
	return results
}

func resetAcknowledged(body []byte, topic string, q resetQueue) bool {
	var res struct{ OffsetTable map[string]*int64 }
	if json.Unmarshal(body, &res) != nil || len(res.OffsetTable) != 1 {
		return false
	}
	for key, offset := range res.OffsetTable {
		var queue resetQueueKey
		return offset != nil && *offset == q.Target && json.Unmarshal([]byte(key), &queue) == nil &&
			queue.Topic == topic && queue.BrokerName == q.Broker && queue.QueueID != nil && *queue.QueueID == q.Queue
	}
	return false
}

func auditReset(actor string, scope resetScope, outcome string, results []resetResult) {
	counts := map[string]int{}
	for _, q := range results {
		counts[q.Status]++
	}
	actorID := sha256.Sum256([]byte(actor))
	slog.Info("consumer offset reset", "actor_id", fmt.Sprintf("%x", actorID[:12]), "environment", scope.Environment,
		"cluster", scope.Cluster, "group", scope.Group, "topic", scope.Topic, "outcome", outcome, "counts", counts)
}
