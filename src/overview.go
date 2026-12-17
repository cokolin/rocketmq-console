package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
)

type brokerMetrics struct {
	Name    string            `json:"name"`
	Cluster string            `json:"cluster"`
	Metrics map[string]string `json:"metrics,omitempty"`
	Error   string            `json:"error,omitempty"`
}

func runtimeStats(ctx context.Context, env environment, addr string) (map[string]string, error) {
	result, err := invoke(ctx, env, addr, 28, nil, nil)
	if err != nil {
		return nil, err
	}
	var stats struct{ Table map[string]string }
	if json.Unmarshal(result.body, &stats) != nil || len(stats.Table) == 0 {
		return nil, errors.New("Broker 未返回运行指标")
	}
	metrics := map[string]string{}
	for _, key := range strings.Fields("putTps getTransferredTps getTotalTps putMessageFailedTimes dispatchBehindBytes msgPutTotalTodayMorning msgPutTotalTodayNow msgGetTotalTodayMorning msgGetTotalTodayNow brokerVersionDesc") {
		if v, ok := stats.Table[key]; ok {
			metrics[key] = v
		}
	}
	if len(metrics) == 0 {
		return nil, errors.New("Broker 指标格式不兼容")
	}
	return metrics, nil
}

// NameServer discovery alone does not authenticate an ACL account.
// Only accept an authenticated runtime read from a Broker that rejects anonymous access.
func verifyBroker(ctx context.Context, env environment) error {
	state, err := env.topology(ctx)
	if err != nil {
		return fmt.Errorf("读取 NameServer 拓扑失败：%w", err)
	}
	var last error = errors.New("未发现主 Broker")
	for _, name := range slices.Sorted(maps.Keys(state.BrokerAddrTable)) {
		addr := state.BrokerAddrTable[name].BrokerAddrs["0"]
		if addr == "" {
			continue
		}
		if _, err = runtimeStats(ctx, env, addr); err != nil {
			if errors.Is(err, errCredentials) {
				return err
			}
			if errors.Is(err, brokerError(16)) {
				return fmt.Errorf("请核对 ACL 账号、密码及集群运行指标读取权限：%w", err)
			}
			last = err
			continue
		}
		_, err = invoke(ctx, environment{}, addr, 28, nil, nil)
		if err == nil {
			return errors.New("Broker 允许匿名读取运行指标，无法验证 ACL 身份，请检查认证配置")
		}
		if !errors.Is(err, brokerError(16)) {
			return fmt.Errorf("无法确认 Broker 的 ACL 认证状态：%w", err)
		}
		return nil
	}
	return last
}

func overview(ctx context.Context, env environment, input map[string]string) (any, error) {
	state, err := env.topology(ctx)
	if err != nil {
		return nil, err
	}
	cluster := input["cluster"]
	topic := input["topic"]
	allowed := map[string]bool{}
	if topic != "" {
		route, routeErr := env.nameserver(ctx, 105, map[string]string{"topic": topic})
		if routeErr != nil {
			return nil, routeErr
		}
		var data topicRoute
		if err := json.Unmarshal(route.body, &data); err != nil {
			return nil, err
		}
		for _, broker := range data.BrokerDatas {
			allowed[broker.Name] = true
		}
	}
	names := slices.Sorted(maps.Keys(state.BrokerAddrTable))
	filtered := names[:0]
	for _, name := range names {
		b := state.BrokerAddrTable[name]
		if (cluster == "" || b.Cluster == cluster) && (topic == "" || allowed[name]) {
			filtered = append(filtered, name)
		}
	}
	names = filtered
	items := make([]brokerMetrics, len(names))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	for i, name := range names {
		if ctx.Err() != nil {
			break
		}
		b := state.BrokerAddrTable[name]
		items[i] = brokerMetrics{Name: name, Cluster: b.Cluster}
		addr := b.BrokerAddrs["0"]
		if addr == "" {
			items[i].Error = "未注册主节点"
			continue
		}
		limit <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-limit }()
			metrics, err := runtimeStats(ctx, env, addr)
			if err != nil {
				items[i].Error = err.Error()
				return
			}
			items[i].Metrics = metrics
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return items, nil
}
