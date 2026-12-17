package main

import (
	"encoding/json"
	"testing"
)

func TestGroupBroadcast(t *testing.T) {
	cases := []struct {
		name     string
		existing string
		input    string
		want     string
	}{
		{name: "defaults to disabled", want: "false"},
		{name: "explicitly enabled", input: "true", want: "true"},
		{name: "preserves existing setting", existing: `"orders":{"groupName":"orders","consumeBroadcastEnable":true}`, want: "true"},
		{name: "can disable existing setting", existing: `"orders":{"groupName":"orders","consumeBroadcastEnable":true}`, input: "false", want: "false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var saved map[string]json.RawMessage
			rpc := func(code int, _ map[string]string, body []byte) (reply, error) {
				switch code {
				case 201:
					return reply{body: []byte(`{"subscriptionGroupTable":{` + tc.existing + `}}`)}, nil
				case 200:
					return reply{}, json.Unmarshal(body, &saved)
				default:
					t.Fatalf("unexpected code %d", code)
					return reply{}, nil
				}
			}
			input := map[string]string{"group": "orders"}
			if tc.input != "" {
				input["consumeBroadcastEnable"] = tc.input
			}
			if _, err := saveGroup(rpc, input, tc.existing == ""); err != nil {
				t.Fatal(err)
			}
			if got := string(saved["consumeBroadcastEnable"]); got != tc.want {
				t.Fatalf("consumeBroadcastEnable = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGroupPatch(t *testing.T) {
	var saved struct {
		ConsumeMessageOrderly bool
		RetryMaxTimes         int
		GroupRetryPolicy      struct {
			Type                   string
			CustomizedRetryPolicy  struct{ Next []int }
			ExponentialRetryPolicy struct{ Initial int }
		}
		Attributes map[string]string
	}
	rpc := func(code int, _ map[string]string, body []byte) (reply, error) {
		switch code {
		case 201:
			return reply{body: []byte(`{"subscriptionGroupTable":{"orders":{"groupName":"orders","retryMaxTimes":7,"groupRetryPolicy":{"type":"CUSTOMIZED","customizedRetryPolicy":{"next":[2000]}},"attributes":{"priority.factor":"50"}}}}`)}, nil
		case 200:
			return reply{}, json.Unmarshal(body, &saved)
		default:
			t.Fatalf("unexpected code %d", code)
			return reply{}, nil
		}
	}
	_, err := saveGroup(rpc, map[string]string{"group": "orders", "consumeMessageOrderly": "true", "priorityFactor": "0", "retryPolicy": "EXPONENTIAL"}, false)
	p := saved.GroupRetryPolicy
	if err != nil || !saved.ConsumeMessageOrderly || saved.RetryMaxTimes != 7 || p.Type != "EXPONENTIAL" || p.ExponentialRetryPolicy.Initial != 5000 || p.CustomizedRetryPolicy.Next[0] != 2000 || saved.Attributes["+priority.factor"] != "0" || len(saved.Attributes) != 1 {
		t.Fatalf("%+v %v", saved, err)
	}
	if _, err = saveGroup(rpc, map[string]string{"group": "orders", "priorityFactor": "101"}, false); err == nil {
		t.Fatal("invalid factor accepted")
	}
}

func TestConnectionUserProtected(t *testing.T) {
	for action, code := range map[string]int{"user-create": 3001, "user-update": 3002, "acl-create": 3006, "acl-update": 3007} {
		input := map[string]string{"action": action, "username": "Connector", "password": "test", "status": "Enable", "type": "Normal", "decision": "Allow", "resources": "Topic:demo", "actions": "Get"}
		if !writes[action] {
			t.Fatal(action)
		}
		if _, err := manageACL(nil, input, "connector"); err == nil {
			t.Fatal(action)
		}
		input["username"] = "reader"
		got := 0
		_, err := manageACL(func(c int, _ map[string]string, _ []byte) (reply, error) { got = c; return reply{}, nil }, input, "connector")
		if err != nil || got != code {
			t.Fatalf("%s got %d %v", action, got, err)
		}
	}
}

func TestUserDeleteRequiresExactConfirmation(t *testing.T) {
	input := map[string]string{"action": "user-delete", "username": "reader", "confirmUsername": "Reader"}
	if _, err := manageACL(nil, input, "connector"); err == nil {
		t.Fatal("case-insensitive confirmation accepted")
	}
	called := 0
	input["confirmUsername"] = "reader"
	_, err := manageACL(func(code int, fields map[string]string, _ []byte) (reply, error) {
		called++
		if code != 3003 || fields["username"] != "reader" {
			t.Fatalf("unexpected delete request %d %#v", code, fields)
		}
		return reply{}, nil
	}, input, "connector")
	if err != nil || called != 1 {
		t.Fatalf("delete failed: %v, calls %d", err, called)
	}
}

func TestACLUpdateReplacesPolicy(t *testing.T) {
	codes := []int{}
	input := map[string]string{"action": "acl-update", "username": "reader", "decision": "Allow", "resources": "Topic:new", "actions": "Get"}
	_, err := manageACL(func(code int, _ map[string]string, _ []byte) (reply, error) {
		codes = append(codes, code)
		return reply{}, nil
	}, input, "connector")
	if err != nil {
		t.Fatal(err)
	}
	want := []int{3008, 3006}
	if len(codes) != len(want) {
		t.Fatalf("codes %v, want %v", codes, want)
	}
	for i := range want {
		if codes[i] != want[i] {
			t.Fatalf("codes %v, want %v", codes, want)
		}
	}
}

func TestTopicCreateOnlySettings(t *testing.T) {
	for _, key := range []string{"messageType", "queueType", "cleanupPolicy"} {
		_, err := saveTopic(func(code int, _ map[string]string, _ []byte) (reply, error) {
			if code != 351 {
				t.Fatalf("unexpected write %d", code)
			}
			return reply{body: []byte(`{"topicName":"demo"}`)}, nil
		}, map[string]string{"topic": "demo", key: "value"}, false)
		if err == nil {
			t.Fatal(key)
		}
	}
}
