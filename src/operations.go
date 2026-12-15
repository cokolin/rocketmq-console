package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

var errInput = errors.New("参数无效或目标不属于所选环境")

type broker struct {
	Name        string `json:"brokerName"`
	Cluster     string
	BrokerAddrs map[string]string
}

type topology struct {
	BrokerAddrTable  map[string]broker
	ClusterAddrTable map[string][]string
}

func operate(ctx context.Context, env environment, input map[string]string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	action := input["action"]
	topic := input["topic"]
	group := input["group"]
	switch action {
	case "clusters":
		return responseJSON(env.nameserver(ctx, 106, nil))
	case "topics":
		response, err := env.nameserver(ctx, 206, nil)
		if err != nil {
			return nil, err
		}
		return listKeys(response.body, "topicList")
	case "topic-route":
		if !validName(topic) {
			return nil, errInput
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
		strings.HasPrefix(action, "group-") && !validName(group) || action == "group" && !validName(group) {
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
		return listKeys(result.body, "subscriptionGroupTable")
	case "group":
		detail, err := rpc(352, map[string]string{"group": group}, nil)
		if err != nil {
			return nil, err
		}
		value := map[string]any{"configuration": json.RawMessage(detail.body)}
		fields := map[string]string{"consumerGroup": group}
		value["connections"] = optionalJSON(rpc(203, fields, nil))
		value["consumption"] = optionalJSON(rpc(208, fields, nil))
		return value, nil
	case "group-create", "group-update":
		return saveGroup(rpc, input, action == "group-create")
	case "group-delete":
		if input["removeOffset"] != "true" && input["removeOffset"] != "false" {
			return nil, errInput
		}
		return responseJSON(rpc(207, map[string]string{"groupName": group, "removeOffset": input["removeOffset"]}, nil))
	case "producers":
		return responseJSON(rpc(328, nil, nil))
	case "users":
		result, err := rpc(3005, map[string]string{"filter": input["filter"]}, nil)
		if err != nil {
			return nil, err
		}
		var users []struct{ Username, UserType, UserStatus string }
		if err := json.Unmarshal(result.body, &users); err != nil {
			return nil, err
		}
		list := make([]map[string]string, 0, len(users))
		for _, user := range users {
			list = append(list, map[string]string{"username": user.Username, "type": user.UserType, "status": user.UserStatus})
		}
		return list, nil
	case "acl", "user-update", "acl-update":
		return manageACL(rpc, input)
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

func listKeys(body []byte, field string) ([]string, error) {
	var wrapper map[string]json.RawMessage
	if err := json.Unmarshal(body, &wrapper); err != nil {
		return nil, err
	}
	output := make([]string, 0)
	if json.Unmarshal(wrapper[field], &output) == nil {
		sort.Strings(output)
		return output, nil
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(wrapper[field], &values); err != nil {
		return nil, err
	}
	for key := range values {
		output = append(output, key)
	}
	sort.Strings(output)
	return output, nil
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
	for _, key := range strings.Fields("brokerName brokerClusterName brokerId brokerIP1 listenPort brokerRole flushDiskType fileReservedTime diskMaxUsedSpaceRatio autoCreateTopicEnable autoCreateSubscriptionGroup authenticationEnabled authorizationEnabled defaultTopicQueueNums enableMixedMessageType") {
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
		switch typ {
		case "NORMAL", "FIFO", "DELAY", "TRANSACTION", "PRIORITY", "LITE", "MIXED":
			fields["attributes"] = "+message.type=" + typ
		default:
			return nil, errInput
		}
	}
	return responseJSON(rpc(17, fields, nil))
}

func saveGroup(rpc brokerRPC, input map[string]string, create bool) (any, error) {
	group := input["group"]
	existing, err := rpc(352, map[string]string{"group": group}, nil)
	if create && err == nil {
		return nil, errors.New("消费组已存在")
	}
	if create && !errors.Is(err, brokerError(26)) {
		return nil, err
	}
	if !create && err != nil {
		return nil, err
	}
	values := map[string]json.RawMessage{"groupName": raw(group), "consumeEnable": raw(true),
		"retryMaxTimes": raw(16), "consumeTimeoutMinute": raw(10)}
	if !create {
		if err := json.Unmarshal(existing.body, &values); err != nil {
			return nil, err
		}
		delete(values, "attributes")
	}
	if enabled := input["consumeEnable"]; enabled != "" {
		if enabled != "true" && enabled != "false" {
			return nil, errInput
		}
		values["consumeEnable"] = raw(enabled == "true")
	}
	for _, key := range []string{"retryMaxTimes", "consumeTimeoutMinute"} {
		if value := input[key]; value != "" {
			n, err := number(value, 0, 10080)
			if err != nil || key == "consumeTimeoutMinute" && n == 0 {
				return nil, errInput
			}
			values[key] = raw(n)
		}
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

func manageACL(rpc brokerRPC, input map[string]string) (any, error) {
	username := input["username"]
	if !validName(username) {
		return nil, errInput
	}
	subject := "User:" + username
	switch input["action"] {
	case "acl":
		return responseJSON(rpc(3009, map[string]string{"subject": subject}, nil))
	case "user-update":
		role, state := input["type"], input["status"]
		if (role != "Super" && role != "Normal") || (state != "Enable" && state != "Disable") {
			return nil, errInput
		}
		user := map[string]string{"username": username, "userType": role, "userStatus": state}
		if input["password"] != "" {
			user["password"] = input["password"]
		}
		return responseJSON(rpc(3002, map[string]string{"username": username}, raw(user)))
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
		return responseJSON(rpc(3007, map[string]string{"subject": subject}, raw(body)))
	}
}
