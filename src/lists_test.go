package main

import "testing"

func TestTopicRouteClusterIsolation(t *testing.T) {
	route := topicRoute{
		BrokerDatas: []broker{{Name: "a", Cluster: "east"}, {Name: "b", Cluster: "west"}},
		QueueDatas:  []queueRoute{{BrokerName: "a"}, {BrokerName: "b", ReadQueueNums: 8, WriteQueueNums: 4}, {BrokerName: "unknown"}},
	}
	route.limitCluster("west")
	if len(route.BrokerDatas) != 1 || route.BrokerDatas[0].Name != "b" || len(route.QueueDatas) != 1 ||
		route.QueueDatas[0].BrokerName != "b" || route.QueueDatas[0].WriteQueueNums != 4 {
		t.Fatalf("wrong cluster route: %+v", route)
	}
	route.limitCluster("missing")
	if len(route.BrokerDatas) != 0 || len(route.QueueDatas) != 0 {
		t.Fatal("missing cluster retained routes")
	}
}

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
	if err := applyTopicTypes(topics, []byte(`{"topicConfigTable":{"a":{"attributes":{"message.type":"DELAY"},"readQueueNums":8,"writeQueueNums":4},"b":{}}}`)); err != nil {
		t.Fatal(err)
	}
	if len(topics["a"].QueueCounts) != 1 || topics["a"].QueueCounts[0] != "8-4" || len(topics["b"].QueueCounts) != 0 {
		t.Fatal("incorrect read/write queue counts")
	}
	if topics["a"].Types[0] != "DELAY" || topics["b"].Types[0] != "UNSPECIFIED" || len(topics["missing"].Types) != 0 {
		t.Fatal("incorrect message type")
	}
}
