package main

import (
	"errors"
	"reflect"
	"testing"
)

func TestTopicOverviewCounters(t *testing.T) {
	var requests []string
	rpc := func(code int, fields map[string]string, _ []byte) (reply, error) {
		switch code {
		case 300:
			if fields["topic"] != "orders" {
				t.Fatalf("unexpected Topic: %v", fields)
			}
			return reply{body: []byte(`{"groupList":["worker-b","worker-a","worker-a"]}`)}, nil
		case 315:
			name, key := fields["statsName"], fields["statsKey"]
			requests = append(requests, name+":"+key)
			switch key {
			case "orders", "orders@worker-a":
				return reply{body: []byte(`{"statsMinute":{"tps":3.5,"sum":210},"statsHour":{"tps":2,"sum":7200},"statsDay":{"tps":1,"sum":86400}}`)}, nil
			case "orders@worker-b":
				return reply{body: []byte(`{"statsMinute":{"tps":1.5,"sum":90},"statsHour":{"tps":1,"sum":3600},"statsDay":{"tps":null,"sum":120}}`)}, nil
			case "idle":
				return reply{Remark: "The stats <TOPIC_PUT_NUMS> <idle> not exist"}, brokerError(1)
			}
		}
		t.Fatalf("unexpected request %d %v", code, fields)
		return reply{}, nil
	}
	result, err := collectTraffic(rpc, "cluster", "orders")
	if err != nil || *result.Written.Minute.TPS != 3.5 || *result.Delivered.Minute.TPS != 5 ||
		*result.Delivered.Hour.Sum != 10800 || result.Delivered.Day.TPS != nil {
		t.Fatalf("unexpected topic metrics: %v, %s", err, raw(result))
	}
	want := []string{"TOPIC_PUT_NUMS:orders", "GROUP_GET_NUMS:orders@worker-a", "GROUP_GET_NUMS:orders@worker-b"}
	if !reflect.DeepEqual(requests, want) {
		t.Fatalf("stats requested: %v, want %v", requests, want)
	}
	unavailable := func(code int, fields map[string]string, body []byte) (reply, error) {
		if code == 300 {
			return reply{}, brokerError(16)
		}
		return rpc(code, fields, body)
	}
	result, err = collectTraffic(unavailable, "cluster", "idle")
	if !errors.Is(err, brokerError(16)) || result.Written == nil || *result.Written.Minute.TPS != 0 || result.Delivered != nil {
		t.Fatalf("expected zero writes and unavailable delivery: %v, %s", err, raw(result))
	}
}

func TestOverviewBacklogFiltersTopicAndKeepsGroupSpeed(t *testing.T) {
	rpc := func(code int, fields map[string]string, _ []byte) (reply, error) {
		if code != 317 || fields["isOrder"] != "false" {
			t.Fatalf("unexpected request: %d %v", code, fields)
		}
		return reply{body: []byte(`{"consumeStatsList":[{"workers":[
			{"consumeTps":5,"offsetTable":{
				"{\"topic\":\"orders\",\"queueId\":0}":{"brokerOffset":20,"consumerOffset":12},
				"{\"topic\":\"orders\",\"queueId\":1}":{"brokerOffset":5,"consumerOffset":8}
			}},
			{"consumeTps":2,"offsetTable":{"{\"topic\":\"refunds\",\"queueId\":0}":{"brokerOffset":15,"consumerOffset":2}}}
		]},{"caught-up":[
			{"consumeTps":7,"offsetTable":{"{\"topic\":\"orders\",\"queueId\":0}":{"brokerOffset":20,"consumerOffset":20}}}
		]}]}`)}, nil
	}
	rows, err := brokerBacklog(rpc, broker{Name: "node", Cluster: "cluster"}, "orders")
	if err != nil || len(rows) != 1 || rows[0].Topic != "orders" || rows[0].Group != "workers" ||
		rows[0].Lag != 8 || *rows[0].ConsumeTPS != 5 {
		t.Fatalf("unexpected backlog: %v, %s", err, raw(rows))
	}
}
