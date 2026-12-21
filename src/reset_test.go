package main

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

func TestResetScopeAndPartialFailure(t *testing.T) {
	scope := resetScope{"test", "cluster", "shared", "orders"}
	initial, target, minimum := int64(1), int64(8), int64(0)
	scan := resetScan{
		members: map[string]string{"a": "a:10911", "b": "b:10911"},
		targets: map[string]int{"a": 2, "b": 1},
		bounds: map[string]map[int]queueBounds{
			"a": {0: {&minimum, &target, 0}, 1: {&minimum, &target, 0}},
			"b": {0: {&minimum, &target, 0}},
		},
	}
	type key struct{ addr, group, topic, id string }
	values := map[key]int64{
		{"a:10911", "shared", "orders", "0"}:  initial,
		{"a:10911", "shared", "orders", "1"}:  initial,
		{"b:10911", "shared", "orders", "0"}:  initial,
		{"a:10911", "shared", "refunds", "0"}: 3,
		{"a:10911", "other", "orders", "0"}:   4,
	}
	online, denied := false, false
	writeCount := 0
	rpc := func(addr string, code int, f map[string]string) (reply, error) {
		switch code {
		case 203:
			if online {
				return reply{}, nil
			}
			return reply{}, notOnline
		case 14:
			v, ok := values[key{addr, f["consumerGroup"], f["topic"], f["queueId"]}]
			if !ok {
				return reply{}, brokerError(22)
			}
			return reply{ExtFields: map[string]string{"offset": strconv.FormatInt(v, 10)}}, nil
		case resetRequest:
			writeCount++
			if f["topic"] != scope.Topic || f["group"] != scope.Group || f["queueId"] == "" || f["offset"] != "8" {
				t.Fatalf("unscoped write: %v", f)
			}
			if denied && f["queueId"] == "1" {
				return reply{}, brokerError(16)
			}
			values[key{addr, f["group"], f["topic"], f["queueId"]}] = target
			id, _ := strconv.Atoi(f["queueId"])
			queue := string(raw(map[string]any{"topic": f["topic"], "brokerName": "a", "queueId": id}))
			return reply{body: raw(map[string]any{"offsetTable": map[string]int64{queue: target}})}, nil
		default:
			t.Fatalf("unexpected request: %d", code)
		}
		return reply{}, nil
	}
	plan, err := previewReset(scope, scan, map[string]string{"mode": "latest"}, rpc)
	if err != nil || len(plan.Queues) != 3 || *plan.Queues[0].Skip != 7 || writeCount != 0 {
		t.Fatalf("bad preview: %+v %v", plan, err)
	}
	online = true
	if err := validateReset(plan, scan, rpc); err == nil || writeCount != 0 {
		t.Fatal("online group passed preflight")
	}
	online = false
	if err := validateReset(plan, scan, rpc); err != nil {
		t.Fatal(err)
	}
	denied = true
	rows := applyReset(plan, rpc)
	if len(rows) != 3 || rows[0].Status != "verified" || *rows[0].Observed != target ||
		rows[1].Status != "denied" || rows[2].Status != "not_attempted" || writeCount != 2 {
		t.Fatalf("unexpected partial result: %+v", rows)
	}
	for k, want := range map[key]int64{
		{"a:10911", "shared", "refunds", "0"}: 3,
		{"a:10911", "other", "orders", "0"}:   4,
		{"b:10911", "shared", "orders", "0"}:  initial,
	} {
		if values[k] != want {
			t.Errorf("out-of-scope write: %v", k)
		}
	}
	if err := validateReset(plan, scan, rpc); err == nil {
		t.Fatal("stale plan accepted after a write")
	}
}

func TestResetRequiresMatchingBrokerAcknowledgement(t *testing.T) {
	q := resetQueue{Broker: "a", Queue: 0, Target: 9}
	for _, tc := range []struct {
		body string
		want bool
	}{
		{`{"offsetTable":{"{\"topic\":\"orders\",\"brokerName\":\"a\",\"queueId\":0}":9}}`, true},
		{`{"offsetTable":{"{\"topic\":\"other\",\"brokerName\":\"a\",\"queueId\":0}":9}}`, false},
		{`{"offsetTable":{"{\"topic\":\"orders\",\"brokerName\":\"a\"}":9}}`, false},
		{`{"offsetTable":{"{\"topic\":\"orders\",\"brokerName\":\"a\",\"queueId\":0}":8}}`, false},
		{`{}`, false},
	} {
		if got := resetAcknowledged([]byte(tc.body), "orders", q); got != tc.want {
			t.Errorf("ack %s = %v, want %v", tc.body, got, tc.want)
		}
	}
}

func TestResetPlanConfirmation(t *testing.T) {
	scope := resetScope{"test", "cluster", "group", "topic"}
	plan := resetPlan{resetScope: scope, ID: "unit-test-reset", Expires: time.Now().Add(time.Minute), actor: "admin"}
	if err := saveResetPlan(plan); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		resetPlans.Lock()
		defer resetPlans.Unlock()
		delete(resetPlans.pending, plan.ID)
		delete(resetPlans.running, scope)
	})
	input := map[string]string{"planId": plan.ID, "confirmGroup": "wrong"}
	if _, err := takeResetPlan(scope, "admin", input); err == nil {
		t.Fatal("wrong confirmation accepted")
	}
	input["confirmGroup"] = scope.Group
	if _, err := takeResetPlan(scope, "other", input); err == nil {
		t.Fatal("different actor accepted")
	}
	other := scope
	other.Topic = "other"
	if _, err := takeResetPlan(other, "admin", input); err == nil {
		t.Fatal("different topic accepted")
	}
	if _, err := takeResetPlan(scope, "admin", input); err != nil {
		t.Fatal(err)
	}
	if _, err := takeResetPlan(scope, "admin", input); err == nil {
		t.Fatal("plan reused")
	}
}

func TestResetRequiresWritable(t *testing.T) {
	_, err := resetGroup(context.Background(), environment{}, map[string]string{"action": "group-reset"})
	if !errors.Is(err, brokerError(16)) {
		t.Fatalf("expected access denied: %v", err)
	}
}

func TestResetPreviewTargets(t *testing.T) {
	scope := resetScope{Topic: "orders", Group: "consumer"}
	minimum, maximum := int64(100), int64(200)
	scan := resetScan{
		members: map[string]string{"a": "a:10911"},
		targets: map[string]int{"a": 1},
		bounds:  map[string]map[int]queueBounds{"a": {0: {&minimum, &maximum, 10000}}},
	}
	rpc := func(address string, code int, fields map[string]string) (reply, error) {
		if address != "a:10911" || fields["topic"] != "orders" || fields["queueId"] != "0" {
			t.Fatalf("unexpected scope: %s %v", address, fields)
		}
		switch code {
		case 14:
			return reply{ExtFields: map[string]string{"offset": "150"}}, nil
		case 29:
			if fields["boundaryType"] != "LOWER" || fields["timestamp"] != "5000" {
				t.Fatal(fields)
			}
			return reply{ExtFields: map[string]string{"offset": "125"}}, nil
		}
		t.Fatalf("unexpected code: %d", code)
		return reply{}, nil
	}
	for _, tc := range []struct {
		input map[string]string
		want  int64
	}{
		{map[string]string{"mode": "earliest"}, 100},
		{map[string]string{"mode": "time", "timestamp": "1970-01-01T00:00:05Z"}, 125},
		{map[string]string{"mode": "time", "timestamp": "1970-01-01T00:00:11Z"}, 200},
		{map[string]string{"mode": "offset", "brokerName": "a", "queue": "0", "offset": "190"}, 190},
	} {
		plan, err := previewReset(scope, scan, tc.input, rpc)
		if err != nil || len(plan.Queues) != 1 || plan.Queues[0].Target != tc.want {
			t.Fatalf("unexpected preview: %v %+v %v", tc.input, plan, err)
		}
	}
	if _, err := previewReset(scope, scan, map[string]string{"mode": "offset", "brokerName": "a", "queue": "0", "offset": "201"}, rpc); err == nil {
		t.Fatal("out-of-range explicit offset accepted")
	}
}
