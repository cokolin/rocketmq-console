package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

type topicWindow struct {
	TPS *float64 `json:"tps"`
	Sum *int64   `json:"sum"`
}

type topicCounters struct {
	Minute topicWindow `json:"statsMinute"`
	Hour   topicWindow `json:"statsHour"`
	Day    topicWindow `json:"statsDay"`
}

type topicMetrics struct {
	Written   *topicCounters `json:"written,omitempty"`
	Delivered *topicCounters `json:"delivered,omitempty"`
}

func collectTraffic(rpc brokerRPC, cluster, topic string) (topicMetrics, error) {
	var metrics topicMetrics
	var written, delivered topicCounters
	var writeErr, deliveryErr error
	if topic == "" {
		written, writeErr = readTopicCounters(rpc, "BROKER_PUT_NUMS", cluster)
		delivered, deliveryErr = readTopicCounters(rpc, "BROKER_GET_NUMS", cluster)
	} else {
		written, writeErr = readTopicCounters(rpc, "TOPIC_PUT_NUMS", topic)
		delivered, deliveryErr = readTopicDeliveries(rpc, topic)
	}
	if writeErr == nil {
		metrics.Written = &written
	} else {
		writeErr = fmt.Errorf("写入指标：%w", writeErr)
	}
	if deliveryErr == nil {
		metrics.Delivered = &delivered
	} else {
		deliveryErr = fmt.Errorf("投递指标：%w", deliveryErr)
	}
	return metrics, errors.Join(writeErr, deliveryErr)
}

func readTopicCounters(rpc brokerRPC, name, key string) (topicCounters, error) {
	res, err := rpc(315, map[string]string{"statsName": name, "statsKey": key}, nil)
	if err != nil {
		// Broker reports a missing counter as SYSTEM_ERROR; match its specific response.
		if errors.Is(err, brokerError(1)) && res.Remark == fmt.Sprintf("The stats <%s> <%s> not exist", name, key) {
			return emptyTopicCounters(), nil
		}
		return topicCounters{}, err
	}
	var stats topicCounters
	if err := json.Unmarshal(res.body, &stats); err != nil {
		return topicCounters{}, errors.New("Broker 未返回有效的 Topic 统计")
	}
	for _, window := range []topicWindow{stats.Minute, stats.Hour, stats.Day} {
		if window.Sum == nil || window.TPS != nil && *window.TPS < 0 || *window.Sum < 0 {
			return topicCounters{}, errors.New("Broker 未返回完整的 Topic 统计")
		}
	}
	return stats, nil
}

func emptyTopicCounters() topicCounters {
	var minuteTPS, hourTPS, dayTPS float64
	var minuteSum, hourSum, daySum int64
	return topicCounters{topicWindow{&minuteTPS, &minuteSum}, topicWindow{&hourTPS, &hourSum}, topicWindow{&dayTPS, &daySum}}
}

func readTopicDeliveries(rpc brokerRPC, topic string) (topicCounters, error) {
	total := emptyTopicCounters()
	res, err := rpc(300, map[string]string{"topic": topic}, nil)
	if err != nil {
		return total, err
	}
	var groups struct{ GroupList []string }
	if json.Unmarshal(res.body, &groups) != nil || groups.GroupList == nil {
		return total, errors.New("Broker 未返回 Topic 消费组列表")
	}
	slices.Sort(groups.GroupList)
	for _, group := range slices.Compact(groups.GroupList) {
		stats, err := readTopicCounters(rpc, "GROUP_GET_NUMS", topic+"@"+group)
		if err != nil {
			return total, err
		}
		addTopicWindow(&total.Minute, stats.Minute)
		addTopicWindow(&total.Hour, stats.Hour)
		addTopicWindow(&total.Day, stats.Day)
	}
	return total, nil
}

func addTopicWindow(total *topicWindow, value topicWindow) {
	*total.Sum += *value.Sum
	if value.TPS == nil {
		total.TPS = nil
	} else if total.TPS != nil {
		*total.TPS += *value.TPS
	}
}
