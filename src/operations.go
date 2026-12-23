package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var errInput = errors.New("参数无效或目标不属于所选环境")

type broker struct {
	Name        string            `json:"brokerName"`
	Cluster     string            `json:"cluster"`
	BrokerAddrs map[string]string `json:"brokerAddrs"`
}

type topology struct {
	BrokerAddrTable  map[string]broker
	ClusterAddrTable map[string][]string
}

// A fan-out operation may otherwise turn a failed login into a partial result.
type authCancelKey struct{}

func operate(ctx context.Context, env environment, input map[string]string) (any, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	result, err := executeOperation(context.WithValue(ctx, authCancelKey{}, cancel), env, input)
	if errors.Is(context.Cause(ctx), errCredentials) {
		return nil, errCredentials
	}
	return result, err
}

func executeOperation(ctx context.Context, env environment, input map[string]string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	action := input["action"]
	topic := input["topic"]
	group := input["group"]
	switch action {
	case "overview":
		return overview(ctx, env, input)
	case "overview-backlog":
		return overviewBacklog(ctx, env, input)
	case "clusters":
		return responseJSON(env.nameserver(ctx, 106, nil))
	case "group-reset-preview", "group-reset":
		return resetGroup(ctx, env, input)
	case "group-retry-topics":
		return groupRetryTopics(ctx, env, group, topic, input["cluster"])
	case "topic-route":
		if !validName(topic) {
			return nil, errInput
		}
		if input["cluster"] != "" {
			return scopedTopicRoute(ctx, env, topic, input["cluster"])
		}
		return responseJSON(env.nameserver(ctx, 105, map[string]string{"topic": topic}))
	case "messages-key", "messages-id", "messages-time":
		if !validName(topic) {
			return nil, errInput
		}
		return messages(ctx, env, input)
	}
	state, err := env.topology(ctx)
	if err != nil {
		return nil, err
	}
	if action == "topics" || action == "topic-names" {
		return topicList(ctx, env, state, action == "topic-names", input["cluster"])
	}
	if action == "topic-delete" {
		if !validName(topic) {
			return nil, errInput
		}
		return deleteTopic(ctx, env, state, input["cluster"], topic)
	}
	addr := input["broker"]
	if !state.contains(addr, writes[action]) {
		return nil, errInput
	}
	if strings.HasPrefix(action, "topic") && !validName(topic) ||
		(strings.HasPrefix(action, "group-") || action == "group") && !validName(group) {
		return nil, errInput
	}
	rpc := func(code int, fields map[string]string, body []byte) (reply, error) {
		return invoke(ctx, env, addr, code, fields, body)
	}
	switch action {
	case "broker":
		result, err := rpc(28, nil, nil)
		if err != nil {
			return nil, err
		}
		config, err := rpc(26, nil, nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{"runtime": json.RawMessage(result.body), "configuration": safeBrokerConfig(string(config.body))}, nil
	case "topic":
		return responseJSON(rpc(351, map[string]string{"topic": topic}, nil))
	case "topic-create", "topic-update":
		return saveTopic(rpc, input, action == "topic-create")
	case "groups":
		result, err := rpc(201, nil, nil)
		if err != nil {
			return nil, err
		}
		return groupList(result.body)
	case "group":
		detail, err := rpc(352, map[string]string{"group": group}, nil)
		if err != nil {
			return nil, err
		}
		value := map[string]any{"configuration": json.RawMessage(detail.body)}
		fields := map[string]string{"consumerGroup": group}
		value["connections"] = optionalJSON(rpc(203, fields, nil))
		stats, err := rpc(208, fields, nil)
		value["consumption"] = optionalJSON(stats, err)
		if err == nil && input["includeProgress"] == "true" {
			if sample, err := groupProgress(stats.body); err == nil {
				value["progress"] = sample
			}
		}
		return value, nil
	case "group-progress":
		stats, err := rpc(208, map[string]string{"consumerGroup": group}, nil)
		if err != nil {
			return nil, err
		}
		return groupProgress(stats.body)
	case "group-create", "group-update":
		return saveGroup(rpc, input, action == "group-create")
	case "group-delete":
		if input["removeOffset"] != "true" && input["removeOffset"] != "false" {
			return nil, errInput
		}
		return responseJSON(rpc(207, map[string]string{"groupName": group, "cleanOffset": input["removeOffset"]}, nil))
	case "producers":
		result, err := rpc(328, nil, nil)
		if err != nil {
			return nil, err
		}
		return producerList(result.body)
	case "users":
		result, err := rpc(3005, map[string]string{"filter": input["filter"]}, nil)
		if err != nil {
			return nil, err
		}
		if len(result.body) == 0 {
			return []any{}, nil
		}
		var users []struct{ Username, UserType, UserStatus string }
		if err := json.Unmarshal(result.body, &users); err != nil {
			return nil, err
		}
		list := make([]map[string]any, 0, len(users))
		for _, user := range users {
			list = append(list, map[string]any{"protected": strings.EqualFold(user.Username, env.AccessKey), "username": user.Username, "type": user.UserType, "status": user.UserStatus})
		}
		return list, nil
	case "acl", "user-create", "user-update", "user-delete", "acl-create", "acl-update":
		return manageACL(rpc, input, env.AccessKey)
	default:
		return nil, errInput
	}
}

type brokerRPC func(int, map[string]string, []byte) (reply, error)

func (env environment) topology(ctx context.Context) (topology, error) {
	response, err := env.nameserver(ctx, 106, nil)
	if err != nil {
		return topology{}, err
	}
	var state topology
	err = json.Unmarshal(response.body, &state)
	return state, err
}

func (state topology) contains(addr string, master bool) bool {
	if addr == "" {
		return false
	}
	for _, broker := range state.BrokerAddrTable {
		for id, value := range broker.BrokerAddrs {
			if value == addr && (!master || id == "0") {
				return true
			}
		}
	}
	return false
}

func validName(value string) bool {
	return value != "" && len(value) <= 255 && strings.TrimSpace(value) == value
}

func deleteTopic(ctx context.Context, env environment, state topology, cluster, topic string) (any, error) {
	members, ok := state.ClusterAddrTable[cluster]
	if !ok || len(members) == 0 {
		return nil, errInput
	}
	results := map[string]string{}
	nameserverUpdate := true
	for _, name := range members {
		addr := state.BrokerAddrTable[name].BrokerAddrs["0"]
		if addr == "" {
			results[name] = "找不到主 Broker"
			nameserverUpdate = false
			continue
		}
		_, err := invoke(ctx, env, addr, 215, map[string]string{"topic": topic}, nil)
		results[addr] = outcome(err)
		nameserverUpdate = nameserverUpdate && err == nil
	}
	if nameserverUpdate {
		for _, addr := range addresses(env.Nameservers) {
			_, err := invoke(ctx, env, addr, 216, map[string]string{"topic": topic, "clusterName": cluster}, nil)
			results["NameServer "+addr] = outcome(err)
		}
	}
	return results, nil
}

func outcome(err error) string {
	if err != nil {
		return err.Error()
	}
	return "成功"
}

func optionalJSON(result reply, err error) any {
	data, err := responseJSON(result, err)
	if err != nil {
		return map[string]string{"error": err.Error()}
	}
	return data
}

func safeBrokerConfig(body string) map[string]string {
	allowed := map[string]bool{}
	for _, key := range strings.Fields("brokerName brokerClusterName brokerId brokerIP1 listenPort brokerRole flushDiskType syncFlushTimeout flushIntervalCommitLog flushCommitLogLeastPages flushCommitLogThoroughInterval fileReservedTime diskMaxUsedSpaceRatio autoCreateTopicEnable autoCreateSubscriptionGroup authenticationEnabled authorizationEnabled defaultTopicQueueNums enableMixedMessageType useServerSideResetOffset popConsumerKVServiceEnable") {
		allowed[key] = true
	}
	result := map[string]string{}
	for _, line := range strings.Split(body, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && allowed[key] {
			result[key] = value
		}
	}
	return result
}

func saveTopic(rpc brokerRPC, input map[string]string, create bool) (any, error) {
	topic := input["topic"]
	existing, err := rpc(351, map[string]string{"topic": topic}, nil)
	if create && err == nil {
		return nil, errors.New("Topic 已存在")
	}
	if create && !errors.Is(err, brokerError(17)) {
		return nil, err
	}
	if !create && err != nil {
		return nil, err
	}
	fields := map[string]string{"topic": topic, "defaultTopic": "TBW102", "readQueueNums": "8", "writeQueueNums": "8",
		"perm": "6", "topicFilterType": "SINGLE_TAG", "topicSysFlag": "0", "order": "false"}
	if !create {
		var current map[string]any
		if err := json.Unmarshal(existing.body, &current); err != nil {
			return nil, err
		}
		if nested, ok := current["topicConfig"].(map[string]any); ok {
			current = nested
		}
		for _, key := range []string{"readQueueNums", "writeQueueNums", "perm", "topicFilterType", "topicSysFlag", "order"} {
			if value, ok := current[key]; ok {
				fields[key] = fmt.Sprint(value)
			}
		}
	}
	for _, setting := range []struct {
		input, key string
		min, max   int
	}{
		{"readQueues", "readQueueNums", 1, 1024}, {"writeQueues", "writeQueueNums", 1, 1024}, {"perm", "perm", 0, 7},
	} {
		if val := input[setting.input]; val != "" {
			if _, err := number(val, setting.min, setting.max); err != nil {
				return nil, err
			}
			fields[setting.key] = val
		}
	}
	if typ := input["messageType"]; typ != "" {
		if !create {
			return nil, errors.New("当前管理台仅在创建时设置消息类型")
		}
		switch typ {
		case "NORMAL", "FIFO", "DELAY", "TRANSACTION", "PRIORITY", "LITE", "MIXED":
			fields["attributes"] = "+message.type=" + typ
		default:
			return nil, errInput
		}
	}
	if input["queueType"] != "" || input["cleanupPolicy"] != "" {
		if !create {
			return nil, errors.New("队列类型和清理策略仅创建时可选")
		}
		attrs := []string{}
		if fields["attributes"] != "" {
			attrs = append(attrs, fields["attributes"])
		}
		if q := input["queueType"]; q != "" {
			if q != "SimpleCQ" && q != "BatchCQ" {
				return nil, errInput
			}
			attrs = append(attrs, "+queue.type="+q)
		}
		if p := input["cleanupPolicy"]; p != "" {
			if p != "DELETE" && p != "COMPACTION" {
				return nil, errInput
			}
			attrs = append(attrs, "+cleanup.policy="+p)
		}
		fields["attributes"] = strings.Join(attrs, ",")
	}
	return responseJSON(rpc(17, fields, nil))
}

func saveGroup(rpc brokerRPC, input map[string]string, create bool) (any, error) {
	group := input["group"]
	// A lookup by group name can auto-create the group on a Broker.
	if isSystemGroup(group) {
		return nil, errInput
	}
	response, err := rpc(201, nil, nil)
	if err != nil {
		return nil, err
	}
	var groups struct{ SubscriptionGroupTable map[string]json.RawMessage }
	if err := json.Unmarshal(response.body, &groups); err != nil {
		return nil, err
	}
	if groups.SubscriptionGroupTable == nil {
		return nil, errors.New("消费组列表不可用")
	}
	current, exists := groups.SubscriptionGroupTable[group]
	if create && exists {
		return nil, errors.New("消费组已存在")
	}
	if !create && !exists {
		return nil, errors.New("消费组已不存在，请刷新")
	}
	values := map[string]json.RawMessage{"groupName": raw(group), "consumeEnable": raw(true), "retryMaxTimes": raw(16), "consumeTimeoutMinute": raw(15)}
	if create {
		values["consumeBroadcastEnable"] = raw(false)
	}
	if exists {
		if err := json.Unmarshal(current, &values); err != nil {
			return nil, err
		}
		if values == nil {
			return nil, errInput
		}
		// RocketMQ accepts only attribute deltas, and merges them on the Broker.
		delete(values, "attributes")
	}
	for _, key := range strings.Fields("consumeEnable consumeMessageOrderly consumeFromMinEnable consumeBroadcastEnable notifyConsumerIdsChangedEnable") {
		if v := input[key]; v != "" {
			if v != "true" && v != "false" {
				return nil, errInput
			}
			values[key] = raw(v == "true")
		}
	}
	for _, spec := range []struct {
		key      string
		min, max int
	}{
		{"retryMaxTimes", 0, 10080}, {"consumeTimeoutMinute", 1, 10080}, {"retryQueueNums", 0, 1024},
		{"brokerId", 0, 2147483647}, {"whichBrokerWhenConsumeSlowly", 0, 2147483647},
	} {
		if v := input[spec.key]; v != "" {
			n, err := number(v, spec.min, spec.max)
			if err != nil {
				return nil, err
			}
			values[spec.key] = raw(n)
		}
	}
	if v := input["priorityFactor"]; v != "" {
		n, err := number(v, 0, 100)
		if err != nil {
			return nil, err
		}
		values["attributes"] = raw(map[string]string{"+priority.factor": strconv.Itoa(n)})
	}
	if typ := input["retryPolicy"]; typ != "" {
		if typ != "CUSTOMIZED" && typ != "EXPONENTIAL" {
			return nil, errInput
		}
		policy := map[string]json.RawMessage{}
		if data := values["groupRetryPolicy"]; len(data) > 0 {
			if err := json.Unmarshal(data, &policy); err != nil || policy == nil {
				return nil, errInput
			}
		}
		policy["type"] = raw(typ)
		if typ == "EXPONENTIAL" && len(policy["exponentialRetryPolicy"]) == 0 {
			policy["exponentialRetryPolicy"] = raw(map[string]int{"initial": 5000, "max": 7200000, "multiplier": 2})
		}
		values["groupRetryPolicy"] = raw(policy)
	}
	return responseJSON(rpc(200, nil, raw(values)))
}

func number(value string, min, max int) (int, error) {
	n, err := strconv.Atoi(value)
	if err != nil || n < min || n > max {
		return 0, errInput
	}
	return n, nil
}

func raw(value any) json.RawMessage {
	output, _ := json.Marshal(value)
	return output
}

func manageACL(rpc brokerRPC, input map[string]string, protected string) (any, error) {
	username := input["username"]
	if !validName(username) {
		return nil, errInput
	}
	if input["action"] != "acl" && strings.EqualFold(username, protected) {
		return nil, errors.New("当前环境的连接账号及其授权不可修改")
	}
	subject := "User:" + username
	switch input["action"] {
	case "acl":
		return responseJSON(rpc(3009, map[string]string{"subject": subject}, nil))
	case "user-create", "user-update":
		code := 3002
		if input["action"] == "user-create" {
			if strings.TrimSpace(input["password"]) == "" {
				return nil, errors.New("新增用户必须设置密码")
			}
			code = 3001
		}
		role, state := input["type"], input["status"]
		if (role != "Super" && role != "Normal") || (state != "Enable" && state != "Disable") {
			return nil, errInput
		}
		user := map[string]string{"username": username, "userType": role, "userStatus": state}
		if input["password"] != "" {
			user["password"] = input["password"]
		}
		return responseJSON(rpc(code, map[string]string{"username": username}, raw(user)))
	case "user-delete":
		if input["confirmUsername"] != username {
			return nil, errors.New("请输入准确的 ACL 用户名以确认删除")
		}
		return responseJSON(rpc(3003, map[string]string{"username": username}, nil))
	default:
		decision := input["decision"]
		actions := addresses(input["actions"])
		resources := addresses(input["resources"])
		if (decision != "Allow" && decision != "Deny") || len(actions) == 0 || len(resources) == 0 {
			return nil, errInput
		}
		entries := make([]map[string]any, 0, len(resources))
		for _, resource := range resources {
			entries = append(entries, map[string]any{"resource": resource, "actions": actions,
				"sourceIps": addresses(input["sourceIps"]), "decision": decision})
		}
		body := map[string]any{"subject": subject, "policies": []any{
			map[string]any{"policyType": "Custom", "entries": entries},
		}}
		code := 3007
		if input["action"] == "acl-create" {
			code = 3006
		}
		return responseJSON(rpc(code, map[string]string{"subject": subject}, raw(body)))
	}
}
