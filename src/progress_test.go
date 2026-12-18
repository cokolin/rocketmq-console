package main

import (
	"encoding/json"
	"testing"
)

func TestGroupProgressFastJSON(t *testing.T) {
	body, err := normalizeJSON([]byte(`{"offsetTable":{
		{"topic":"orders","brokerName":"broker-a","queueId":0}:{"brokerOffset":9007199254740997,"consumerOffset":9007199254740993},
		{"topic":"orders","brokerName":"broker-a","queueId":1}:{"brokerOffset":10}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	sample, err := groupProgress(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(sample.Queues) != 2 {
		t.Fatalf("expected two queues, got %v", sample.Queues)
	}
	want := []string{
		`{"topic":"orders","brokerName":"broker-a","queueId":0,"brokerOffset":"9007199254740997","consumerOffset":"9007199254740993"}`,
		`{"topic":"orders","brokerName":"broker-a","queueId":1,"brokerOffset":"10","consumerOffset":null}`,
	}
	for _, queue := range sample.Queues {
		got, err := json.Marshal(queue)
		if err != nil || queue.QueueID < 0 || queue.QueueID >= len(want) || string(got) != want[queue.QueueID] {
			t.Fatalf("unexpected queue %s: %v", got, err)
		}
	}
}
