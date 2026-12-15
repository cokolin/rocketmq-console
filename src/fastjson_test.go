package main

import (
	"encoding/json"
	"testing"
)

func TestNormalizeRocketMQMapKeys(t *testing.T) {
	for _, input := range []string{
		`{"brokerAddrs":{0:"127.0.0.1:10911"}}`,
		`{"offsetTable":{{"brokerName":"test","queueId":0}:{"consumerOffset":42}}}`,
	} {
		result, err := normalizeJSON([]byte(input))
		if err != nil || !json.Valid(result) {
			t.Fatalf("failed to normalize %s: %s (%v)", input, result, err)
		}
	}
	result, err := normalizeJSON([]byte(`{"brokerAddrs":{0:"127.0.0.1:10911"}}`))
	if err != nil || string(result) != `{"brokerAddrs":{"0":"127.0.0.1:10911"}}` {
		t.Fatalf("unexpected normalized topology: %s (%v)", result, err)
	}
}
