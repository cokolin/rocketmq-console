package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type topicSummary struct {
	Name        string   `json:"name"`
	Types       []string `json:"types,omitempty"`
	QueueCounts []string `json:"queueCounts,omitempty"`
	System      bool     `json:"system"`
}

func topicList(ctx context.Context, env environment, state topology, namesOnly bool, cluster string) (any, error) {
	code := 206
	var fields map[string]string
	if cluster != "" {
		if len(state.ClusterAddrTable[cluster]) == 0 {
			return nil, errInput
		}
		code = 224
		fields = map[string]string{"cluster": cluster}
	}
	response, err := env.nameserver(ctx, code, fields)
	if err != nil {
		return nil, err
	}
	var names struct{ TopicList []string }
	if err := json.Unmarshal(response.body, &names); err != nil {
		return nil, err
	}

	topics := make(map[string]*topicSummary)
	for _, name := range names.TopicList {
		system := isSystemTopic(name, state)
		topics[name] = &topicSummary{Name: name, System: system}
	}

	var warnings []string
	// Dashboard combines NameServer and Broker system topics. Keep partial results on failure.
	ns, err := env.nameserver(ctx, 304, nil)
	if err != nil || markSystemTopics(topics, ns.body) != nil {
		warnings = append(warnings, "NameServer 系统 Topic 列表读取失败")
	}
	if !namesOnly {
		for _, node := range state.BrokerAddrTable {
			if cluster != "" && node.Cluster != cluster {
				continue
			}
			addr := node.BrokerAddrs["0"]
			if addr == "" {
				warnings = append(warnings, node.Name+" 无主节点")
				continue
			}
			configs, err := invoke(ctx, env, addr, 21, nil, nil)
			if err == nil {
				err = applyTopicTypes(topics, configs.body)
			}
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s 的 Topic 类型和队列数读取失败", node.Name))
			}
			systemTopics, err := invoke(ctx, env, addr, 305, nil, nil)
			if err != nil || markSystemTopics(topics, systemTopics.body) != nil {
				warnings = append(warnings, fmt.Sprintf("%s 的系统 Topic 列表读取失败", node.Name))
			}
		}
	}

	rows := make([]*topicSummary, 0, len(topics))
	for _, topic := range topics {
		slices.Sort(topic.Types)
		slices.Sort(topic.QueueCounts)
		rows = append(rows, topic)
	}
	slices.SortFunc(rows, func(a, b *topicSummary) int { return cmp.Compare(a.Name, b.Name) })
	slices.Sort(warnings)
	return map[string]any{"rows": rows, "warnings": warnings}, nil
}

func isSystemTopic(name string, state topology) bool {
	switch name {
	case "TBW102", "BenchmarkTest", "SELF_TEST_TOPIC", "OFFSET_MOVED_EVENT", "SCHEDULE_TOPIC_XXXX", "TRANS_CHECK_MAX_TIME_TOPIC", "TRANS_CHECK_MAX_TIME_TOPIC_V2":
		return true
	}
	if _, ok := state.BrokerAddrTable[name]; ok {
		return true
	}
	if _, ok := state.ClusterAddrTable[strings.TrimSuffix(name, "_REPLY_TOPIC")]; ok {
		return true
	}
	return strings.HasPrefix(strings.ToUpper(name), "RMQ_SYS_") || strings.HasPrefix(name, "%RETRY%") || strings.HasPrefix(name, "%DLQ%")
}

func markSystemTopics(topics map[string]*topicSummary, data []byte) error {
	var system struct{ TopicList []string }
	if err := json.Unmarshal(data, &system); err != nil {
		return err
	}
	for _, name := range system.TopicList {
		if topic := topics[name]; topic != nil {
			topic.System = true
		}
	}
	return nil
}

func applyTopicTypes(topics map[string]*topicSummary, data []byte) error {
	var configs struct {
		TopicConfigTable map[string]struct {
			Attributes     map[string]string
			ReadQueueNums  *int
			WriteQueueNums *int
		}
	}
	if err := json.Unmarshal(data, &configs); err != nil {
		return err
	}
	for name, config := range configs.TopicConfigTable {
		topic := topics[name]
		if topic == nil {
			continue
		}
		kind := config.Attributes["message.type"]
		if kind == "" {
			kind = "UNSPECIFIED"
		}
		if !slices.Contains(topic.Types, kind) {
			topic.Types = append(topic.Types, kind)
		}
		if config.ReadQueueNums != nil && config.WriteQueueNums != nil {
			pair := fmt.Sprintf("%d-%d", *config.ReadQueueNums, *config.WriteQueueNums)
			if !slices.Contains(topic.QueueCounts, pair) {
				topic.QueueCounts = append(topic.QueueCounts, pair)
			}
		}
	}
	return nil
}

type groupSummary struct {
	ConsumeMessageOrderly          bool                  `json:"consumeMessageOrderly"`
	ConsumeFromMinEnable           bool                  `json:"consumeFromMinEnable"`
	ConsumeBroadcastEnable         bool                  `json:"consumeBroadcastEnable"`
	RetryQueueNums                 int                   `json:"retryQueueNums"`
	BrokerID                       int64                 `json:"brokerId"`
	WhichBrokerWhenConsumeSlowly   int64                 `json:"whichBrokerWhenConsumeSlowly"`
	NotifyConsumerIdsChangedEnable bool                  `json:"notifyConsumerIdsChangedEnable"`
	GroupRetryPolicy               struct{ Type string } `json:"groupRetryPolicy"`
	Attributes                     map[string]string     `json:"attributes"`
	PriorityFactor                 string                `json:"priorityFactor"`
	RetryPolicy                    string                `json:"retryPolicy"`
	Name                           string                `json:"name"`
	System                         bool                  `json:"system"`
	ConsumeEnable                  bool                  `json:"consumeEnable"`
	RetryMaxTimes                  int                   `json:"retryMaxTimes"`
	ConsumeTimeoutMinute           int                   `json:"consumeTimeoutMinute"`
}

func groupList(data []byte) ([]groupSummary, error) {
	var groups struct{ SubscriptionGroupTable map[string]groupSummary }
	if err := json.Unmarshal(data, &groups); err != nil {
		return nil, err
	}
	rows := make([]groupSummary, 0, len(groups.SubscriptionGroupTable))
	for name, group := range groups.SubscriptionGroupTable {
		group.Name = name
		group.PriorityFactor = group.Attributes["priority.factor"]
		if group.PriorityFactor == "" {
			group.PriorityFactor = "100"
		}
		group.RetryPolicy = group.GroupRetryPolicy.Type
		if group.RetryPolicy == "" {
			group.RetryPolicy = "CUSTOMIZED"
		}
		group.Attributes = nil
		group.System = isSystemGroup(name)
		rows = append(rows, group)
	}
	slices.SortFunc(rows, func(a, b groupSummary) int { return cmp.Compare(a.Name, b.Name) })
	return rows, nil
}

func isSystemGroup(name string) bool {
	switch name {
	case "TOOLS_CONSUMER", "FILTERSRV_CONSUMER", "SELF_TEST_C_GROUP", "CID_ONS-HTTP-PROXY",
		"CID_ONSAPI_PULL", "CID_ONSAPI_PERMISSION", "CID_ONSAPI_OWNER", "SCHEDULE_CONSUMER", "__MONITOR_CONSUMER":
		return true
	}
	return strings.HasPrefix(strings.ToUpper(name), "CID_RMQ_SYS_")
}

func producerList(data []byte) ([]map[string]any, error) {
	var table struct{ Data map[string][]map[string]any }
	if err := json.Unmarshal(data, &table); err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0)
	for _, group := range slices.Sorted(maps.Keys(table.Data)) {
		for _, client := range table.Data[group] {
			if client == nil {
				continue
			}
			rows = append(rows, map[string]any{"生产者组": group, "客户端 ID": client["clientId"],
				"地址": client["remoteIP"], "版本": client["version"], "最近更新时间": client["lastUpdateTimestamp"]})
		}
	}
	return rows, nil
}
