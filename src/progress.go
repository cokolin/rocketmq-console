package main

import (
	"encoding/json"
	"errors"
	"time"
)

type queueProgress struct {
	Topic          string `json:"topic"`
	BrokerName     string `json:"brokerName"`
	QueueID        int    `json:"queueId"`
	BrokerOffset   int64  `json:"brokerOffset,string"`
	ConsumerOffset *int64 `json:"consumerOffset,string"`
}

type progressSample struct {
	SampledAt int64           `json:"sampledAt"`
	Queues    []queueProgress `json:"queues"`
}

func groupProgress(body []byte) (progressSample, error) {
	var stats struct {
		OffsetTable map[string]struct {
			BrokerOffset   *int64
			ConsumerOffset *int64
		}
	}
	if err := json.Unmarshal(body, &stats); err != nil || stats.OffsetTable == nil {
		return progressSample{}, errors.New("Broker 未返回消费队列位点")
	}
	sample := progressSample{SampledAt: time.Now().UnixMilli(), Queues: make([]queueProgress, 0, len(stats.OffsetTable))}
	for key, offsets := range stats.OffsetTable {
		var queue queueProgress
		// normalizeJSON has already converted FastJSON object keys to strings.
		if err := json.Unmarshal([]byte(key), &queue); err != nil || queue.Topic == "" || offsets.BrokerOffset == nil {
			return progressSample{}, errors.New("Broker 返回的消费队列位点无效")
		}
		queue.BrokerOffset = *offsets.BrokerOffset
		queue.ConsumerOffset = offsets.ConsumerOffset
		sample.Queues = append(sample.Queues, queue)
	}
	return sample, nil
}
