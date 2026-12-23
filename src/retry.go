package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
)

type retryTopic struct {
	Topic   string   `json:"topic"`
	Kind    string   `json:"kind"`
	Status  string   `json:"status"`
	Brokers []string `json:"brokers,omitempty"`
}

func groupRetryTopics(ctx context.Context, env environment, group, topic, cluster string) ([]retryTopic, error) {
	if !resetResource.MatchString(group) || (topic != "" && !resetResource.MatchString(topic)) {
		return nil, errInput
	}
	items := []retryTopic{{Topic: "%RETRY%" + group, Kind: "GROUP_RETRY"}, {Topic: "%DLQ%" + group, Kind: "DEAD_LETTER"}}
	if topic != "" {
		items = append(items, retryTopic{Topic: "%RETRY%" + group + "_" + topic, Kind: "POP_RETRY_V1"},
			retryTopic{Topic: "%RETRY%" + group + "+" + topic, Kind: "POP_RETRY_V2"})
	}
	for i := range items {
		item := &items[i]
		res, err := env.nameserver(ctx, 105, map[string]string{"topic": item.Topic})
		if errors.Is(err, brokerError(17)) {
			item.Status = "no_route"
			continue
		}
		var route topicRoute
		if err != nil || json.Unmarshal(res.body, &route) != nil || len(route.BrokerDatas) == 0 {
			item.Status = "unverified"
			continue
		}
		route.limitCluster(cluster)
		if len(route.BrokerDatas) == 0 {
			item.Status = "no_route"
			continue
		}
		item.Status = "registered"
		for _, b := range route.BrokerDatas {
			item.Brokers = append(item.Brokers, b.Name)
		}
		slices.Sort(item.Brokers)
	}
	return items, nil
}
