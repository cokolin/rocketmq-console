package main

import "testing"

func TestTopicClassification(t *testing.T) {
	state := topology{ClusterAddrTable: map[string][]string{"shop": {"ss"}}, BrokerAddrTable: map[string]broker{"ss": {}}}
	for _, name := range []string{"shop", "ss", "shop_REPLY_TOPIC", "RMQ_SYS_TRANS_HALF_TOPIC", "%DLQ%g", "BenchmarkTest"} {
		if !isSystemTopic(name, state) {
			t.Error(name)
		}
	}
	if isSystemTopic("shop%topic_delay_0", state) {
		t.Fatal("business topic hidden")
	}
	topics := map[string]*topicSummary{"sys": {}, "a": {}, "b": {}, "missing": {}}
	if err := markSystemTopics(topics, []byte(`{"topicList":["sys","other"]}`)); err != nil || !topics["sys"].System {
		t.Fatal(err)
	}
	if err := applyTopicTypes(topics, []byte(`{"topicConfigTable":{"a":{"attributes":{"message.type":"DELAY"}},"b":{}}}`)); err != nil {
		t.Fatal(err)
	}
	if topics["a"].Types[0] != "DELAY" || topics["b"].Types[0] != "UNSPECIFIED" || len(topics["missing"].Types) != 0 {
		t.Fatal("incorrect message type")
	}
}
