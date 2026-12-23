package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/apache/rocketmq-client-go/v2/primitive"
)

type queueRoute struct {
	BrokerName     string `json:"brokerName"`
	ReadQueueNums  int    `json:"readQueueNums"`
	WriteQueueNums int    `json:"writeQueueNums"`
	Perm           int    `json:"perm"`
}

type topicRoute struct {
	BrokerDatas []broker     `json:"brokerDatas"`
	QueueDatas  []queueRoute `json:"queueDatas"`
}

func (route *topicRoute) limitCluster(cluster string) {
	if cluster == "" {
		return
	}
	route.BrokerDatas = slices.DeleteFunc(route.BrokerDatas, func(b broker) bool {
		return b.Cluster != cluster
	})
	members := make(map[string]bool, len(route.BrokerDatas))
	for _, b := range route.BrokerDatas {
		members[b.Name] = true
	}
	route.QueueDatas = slices.DeleteFunc(route.QueueDatas, func(q queueRoute) bool {
		return !members[q.BrokerName]
	})
}

func scopedTopicRoute(ctx context.Context, env environment, topic, cluster string) (topicRoute, error) {
	var route topicRoute
	result, err := env.nameserver(ctx, 105, map[string]string{"topic": topic})
	if err != nil {
		return route, err
	}
	if err := json.Unmarshal(result.body, &route); err != nil {
		return route, err
	}
	route.limitCluster(cluster)
	if cluster != "" && len(route.BrokerDatas) == 0 {
		return route, errors.New("当前集群没有该 Topic 的路由")
	}
	return route, nil
}

func messages(ctx context.Context, env environment, input map[string]string) (any, error) {
	topic := input["topic"]
	route, err := scopedTopicRoute(ctx, env, topic, input["cluster"])
	if err != nil {
		return nil, err
	}
	switch input["action"] {
	case "messages-time":
		return scanQueue(ctx, env, input, route)
	case "messages-id":
		id := input["messageId"]
		if !validName(id) {
			return nil, errInput
		}
		matches, found, err := byOffsetID(ctx, env, route, topic, id)
		if found || err != nil {
			return matches, err
		}
		return byIndex(ctx, env, route, topic, id, "0", strconv.FormatInt(time.Now().UnixMilli(), 10), true)
	default:
		if !validName(input["key"]) {
			return nil, errInput
		}
		from, to, err := window(input)
		if err != nil {
			return nil, err
		}
		return byIndex(ctx, env, route, topic, input["key"], from, to, false)
	}
}

func window(input map[string]string) (string, string, error) {
	from, err := time.Parse(time.RFC3339, input["from"])
	if err != nil {
		return "", "", errInput
	}
	to, err := time.Parse(time.RFC3339, input["to"])
	if err != nil || !to.After(from) {
		return "", "", errInput
	}
	return strconv.FormatInt(from.UnixMilli(), 10), strconv.FormatInt(to.UnixMilli(), 10), nil
}

func scanQueue(ctx context.Context, env environment, input map[string]string, route topicRoute) (any, error) {
	name := input["brokerName"]
	queue, err := number(input["queue"], 0, 65535)
	if err != nil {
		return nil, err
	}
	var addr string
	for _, node := range route.BrokerDatas {
		if node.Name == name {
			addr = node.BrokerAddrs["0"]
		}
	}
	validQueue := false
	for _, data := range route.QueueDatas {
		if data.BrokerName == name && queue < data.ReadQueueNums {
			validQueue = true
		}
	}
	if addr == "" || !validQueue {
		return nil, errInput
	}
	from, to, err := window(input)
	if err != nil {
		return nil, err
	}
	topic := input["topic"]
	fields := map[string]string{"topic": topic, "queueId": input["queue"], "timestamp": from, "boundaryType": "LOWER"}
	startResult, err := invoke(ctx, env, addr, 29, fields, nil)
	if errors.Is(err, brokerError(26)) {
		return map[string]any{"messages": []any{}, "hasMore": false}, nil
	}
	if err != nil {
		return nil, err
	}
	start, err := strconv.ParseInt(startResult.ExtFields["offset"], 10, 64)
	if err != nil {
		return nil, errors.New("Broker 未返回起始位点")
	}
	if cursor := input["offset"]; cursor != "" {
		offset, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || offset < 0 {
			return nil, errInput
		}
		start = max(start, offset)
	}
	fields["timestamp"] = to
	fields["boundaryType"] = "UPPER"
	endResult, err := invoke(ctx, env, addr, 29, fields, nil)
	if errors.Is(err, brokerError(26)) {
		return map[string]any{"messages": []any{}, "hasMore": false}, nil
	}
	if err != nil {
		return nil, err
	}
	end, err := strconv.ParseInt(endResult.ExtFields["offset"], 10, 64)
	if err != nil {
		return nil, errors.New("Broker 未返回结束位点")
	}
	if start > end {
		return map[string]any{"messages": []any{}, "hasMore": false}, nil
	}
	consumerGroup, err := queryConsumerGroup(ctx, env, addr)
	if err != nil {
		return nil, err
	}
	if consumerGroup == "" {
		return map[string]any{"messages": []any{}, "hasMore": false}, nil
	}
	pull := map[string]string{"consumerGroup": "rocketmq-console-query", "topic": topic,
		"queueId": input["queue"], "queueOffset": strconv.FormatInt(start, 10),
		"maxMsgNums": strconv.FormatInt(min(end-start+1, 20), 10),
		"sysFlag":    "4", "commitOffset": "0", "suspendTimeoutMillis": "0", "subscription": "*",
		"subVersion": "0", "expressionType": "TAG", "maxMsgBytes": "1048576"}
	pull["consumerGroup"] = consumerGroup
	page, err := invoke(ctx, env, addr, 11, pull, nil)
	if err != nil && !errors.Is(err, brokerError(19)) && !errors.Is(err, brokerError(20)) &&
		!errors.Is(err, brokerError(21)) {
		return nil, err
	}
	next, err := strconv.ParseInt(page.ExtFields["nextBeginOffset"], 10, 64)
	if err != nil {
		return nil, errors.New("Broker 未返回下一页位点")
	}
	decoded, err := decodeMessages(page.body)
	if err != nil {
		return nil, err
	}
	lower, _ := strconv.ParseInt(from, 10, 64)
	upper, _ := strconv.ParseInt(to, 10, 64)
	output := make([]map[string]any, 0)
	for _, msg := range decoded {
		if msg.Topic == topic && msg.StoreTimestamp >= lower && msg.StoreTimestamp <= upper {
			output = append(output, messageView(msg))
		}
	}
	return map[string]any{"messages": output, "nextOffset": strconv.FormatInt(next, 10),
		"hasMore": next > start && next <= end}, nil
}

func queryConsumerGroup(ctx context.Context, env environment, addr string) (string, error) {
	response, err := invoke(ctx, env, addr, 201, nil, nil)
	if err != nil {
		return "", err
	}
	var groups struct {
		SubscriptionGroupTable map[string]json.RawMessage `json:"subscriptionGroupTable"`
	}
	if err := json.Unmarshal(response.body, &groups); err != nil {
		return "", err
	}
	if len(groups.SubscriptionGroupTable) == 0 {
		return "", nil
	}
	if _, ok := groups.SubscriptionGroupTable["rocketmq-console-query"]; ok {
		return "rocketmq-console-query", nil
	}
	keys := make([]string, 0, len(groups.SubscriptionGroupTable))
	for key := range groups.SubscriptionGroupTable {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys[0], nil
}

func byOffsetID(ctx context.Context, env environment, route topicRoute, topic, id string) ([]map[string]any, bool, error) {
	data, err := hex.DecodeString(id)
	if err != nil || len(data) != 16 && len(data) != 28 {
		return nil, false, nil
	}
	ipLength := len(data) - 12
	ip := net.IP(data[:ipLength])
	port := binary.BigEndian.Uint32(data[ipLength:])
	addr := net.JoinHostPort(ip.String(), strconv.FormatUint(uint64(port), 10))
	for _, broker := range route.BrokerDatas {
		for _, target := range broker.BrokerAddrs {
			if target != addr {
				continue
			}
			offset := binary.BigEndian.Uint64(data[ipLength+4:])
			response, err := invoke(ctx, env, target, 33, map[string]string{"topic": topic,
				"offset": strconv.FormatUint(offset, 10)}, nil)
			if err != nil {
				return nil, true, err
			}
			messages, err := decodeMessages(response.body)
			result := make([]map[string]any, 0, len(messages))
			for _, message := range messages {
				if message.Topic == topic {
					result = append(result, messageView(message))
				}
			}
			return result, true, err
		}
	}
	return nil, false, nil
}

func byIndex(ctx context.Context, env environment, route topicRoute, topic, key, from, to string, unique bool) (any, error) {
	fields := map[string]string{"topic": topic, "key": key, "maxNum": "20", "beginTimestamp": from, "endTimestamp": to}
	if unique {
		fields["_UNIQUE_KEY_QUERY"] = "true"
	}
	output := make([]*primitive.MessageExt, 0)
	seen := map[string]bool{}
	var failures []string
	for _, broker := range route.BrokerDatas {
		addr := broker.BrokerAddrs["0"]
		if addr == "" {
			failures = append(failures, broker.Name+" 无主 Broker")
			continue
		}
		response, err := invoke(ctx, env, addr, 12, fields, nil)
		if errors.Is(err, brokerError(22)) {
			continue
		}
		if err != nil {
			failures = append(failures, broker.Name+" "+err.Error())
			continue
		}
		values, err := decodeMessages(response.body)
		if err != nil {
			failures = append(failures, broker.Name+" "+err.Error())
			continue
		}
		for _, value := range values {
			if value.Topic != topic || seen[value.OffsetMsgId] {
				continue
			}
			if unique && value.MsgId != key && value.GetProperty("UNIQ_KEY") != key {
				continue
			}
			seen[value.OffsetMsgId] = true
			output = append(output, value)
		}
	}
	sort.Slice(output, func(i, j int) bool { return output[i].StoreTimestamp < output[j].StoreTimestamp })
	matches := make([]map[string]any, 0, min(len(output), 20))
	for _, value := range output[:min(len(output), 20)] {
		matches = append(matches, messageView(value))
	}
	return map[string]any{"messages": matches, "errors": failures}, nil
}

func decodeMessages(body []byte) (messages []*primitive.MessageExt, err error) {
	// The SDK decoder expects complete commit-log records.
	for remaining := body; len(remaining) > 0; {
		if len(remaining) < 8 {
			return nil, errors.New("消息记录不完整")
		}
		size := int(binary.BigEndian.Uint32(remaining))
		if size < 8 || size > len(remaining) {
			return nil, errors.New("消息记录长度无效")
		}
		remaining = remaining[size:]
	}
	defer func() {
		if recover() != nil {
			messages = nil
			err = errors.New("消息记录解码失败")
		}
	}()
	return primitive.DecodeMessage(body), nil
}

func messageView(message *primitive.MessageExt) map[string]any {
	preview := message.Body[:min(len(message.Body), 8192)]
	return map[string]any{"topic": message.Topic, "id": message.MsgId, "offsetId": message.OffsetMsgId,
		"keys": message.GetProperty("KEYS"), "storedAt": time.UnixMilli(message.StoreTimestamp).Format(time.RFC3339Nano),
		"offset": strconv.FormatInt(message.QueueOffset, 10), "bodyBytes": len(message.Body),
		"properties": message.GetProperties(), "body": string(bytes.ToValidUTF8(preview, []byte("�")))}
}
