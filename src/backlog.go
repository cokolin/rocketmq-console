package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

type backlogRow struct {
	Cluster    string   `json:"cluster"`
	Broker     string   `json:"broker"`
	Group      string   `json:"group"`
	Topic      string   `json:"topic"`
	Lag        int64    `json:"lag,string"`
	WriteTPS   *float64 `json:"writeTps"`
	ConsumeTPS *float64 `json:"consumeTps"`
}

type backlogOverview struct {
	Partial   bool         `json:"partial,omitempty"`
	Rows      []backlogRow `json:"rows"`
	Warnings  []string     `json:"warnings,omitempty"`
	SampledAt int64        `json:"sampledAt"`
}

type backlogStats struct {
	ConsumeTPS  *float64
	OffsetTable map[string]struct{ BrokerOffset, ConsumerOffset *int64 }
}

func brokerBacklog(rpc brokerRPC, b broker, topic string) ([]backlogRow, error) {
	res, err := rpc(317, map[string]string{"isOrder": "false"}, nil)
	if err != nil {
		return nil, err
	}
	var stats struct{ ConsumeStatsList []map[string][]backlogStats }
	if json.Unmarshal(res.body, &stats) != nil || stats.ConsumeStatsList == nil {
		return nil, errors.New("Broker 未返回有效的消费统计")
	}
	var rows []backlogRow
	for _, groups := range stats.ConsumeStatsList {
		for group, blocks := range groups {
			for _, block := range blocks {
				var name string
				var lag int64
				for key, offsets := range block.OffsetTable {
					var queue queueProgress
					if json.Unmarshal([]byte(key), &queue) != nil || queue.Topic == "" ||
						(name != "" && name != queue.Topic) || offsets.BrokerOffset == nil || offsets.ConsumerOffset == nil {
						return nil, errors.New("Broker 返回的消费队列位点无效")
					}
					name = queue.Topic
					lag += max(0, *offsets.BrokerOffset-max(0, *offsets.ConsumerOffset))
				}
				if lag > 0 && (topic == "" || name == topic) {
					rows = append(rows, backlogRow{Cluster: b.Cluster, Broker: b.Name, Group: group, Topic: name, Lag: lag, ConsumeTPS: block.ConsumeTPS})
				}
			}
		}
	}
	return rows, nil
}

func overviewBacklog(ctx context.Context, env environment, input map[string]string) (any, error) {
	topic := input["topic"]
	brokers, err := overviewBrokers(ctx, env, input["cluster"], topic)
	if err != nil {
		return nil, err
	}
	result := backlogOverview{Rows: []backlogRow{}}
	if len(brokers) == 0 {
		return nil, errors.New("当前范围没有可读取堆积的 Broker")
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	limit := make(chan struct{}, 4)
	for _, b := range brokers {
		if ctx.Err() != nil {
			break
		}
		limit <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-limit }()
			addr := b.BrokerAddrs["0"]
			if addr == "" {
				mu.Lock()
				result.Partial = true
				result.Warnings = append(result.Warnings, b.Name+"：未注册主节点")
				mu.Unlock()
				return
			}
			rpc := func(code int, fields map[string]string, _ []byte) (reply, error) {
				return invoke(ctx, env, addr, code, fields, nil)
			}
			rows, err := brokerBacklog(rpc, b, topic)
			var warning string
			if err != nil {
				warning = "堆积读取失败：" + err.Error()
			} else if !backlogWriteRates(ctx, env, addr, rows) {
				warning = "部分 Topic 写入速度不可用"
			}
			mu.Lock()
			if err != nil {
				result.Partial = true
			}
			result.Rows = append(result.Rows, rows...)
			if warning != "" {
				result.Warnings = append(result.Warnings, b.Name+"："+warning)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(result.Rows, func(a, b backlogRow) int {
		return cmp.Or(cmp.Compare(b.Lag, a.Lag), cmp.Compare(a.Cluster, b.Cluster), cmp.Compare(a.Broker, b.Broker),
			cmp.Compare(a.Topic, b.Topic), cmp.Compare(a.Group, b.Group))
	})
	slices.Sort(result.Warnings)
	result.SampledAt = time.Now().UnixMilli()
	return result, nil
}

func backlogWriteRates(ctx context.Context, env environment, address string, rows []backlogRow) bool {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	rpc := func(code int, fields map[string]string, _ []byte) (reply, error) {
		return invoke(ctx, env, address, code, fields, nil)
	}
	rates := map[string]*float64{}
	complete := true
	// Query each Topic once per Broker, starting with the largest backlog.
	slices.SortFunc(rows, func(a, b backlogRow) int { return cmp.Compare(b.Lag, a.Lag) })
	for i := range rows {
		name := rows[i].Topic
		rate, exists := rates[name]
		if !exists {
			if ctx.Err() != nil {
				return false
			}
			stats, err := readTopicCounters(rpc, "TOPIC_PUT_NUMS", name)
			if err == nil {
				rate = stats.Minute.TPS
			}
			rates[name] = rate
		}
		rows[i].WriteTPS = rate
		complete = complete && rate != nil
	}
	return complete
}
