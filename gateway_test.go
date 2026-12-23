package main

import (
	"encoding/json"
	"testing"
)

func TestGatewayVerdict(t *testing.T) {
	ping := Result{Method: "Ping", OK: true, MS: 9}
	arp := Result{Method: "ARP", OK: true, MS: 2}
	silent := Result{Method: "Ping", Detail: "未收到响应"}
	failed := Result{Method: "ARP", Error: true, Detail: "permission denied"}
	for _, tc := range []struct {
		parts           []Result
		method, verdict string
		ms              int64
	}{
		{[]Result{silent, arp}, "ARP", "offline", 2},
		{[]Result{ping, arp}, "Ping + ARP", "offline", 2},
		{[]Result{ping, failed}, "Ping", "offline", 9},
		{[]Result{silent, failed}, "Ping + ARP", "unknown", 0},
		{[]Result{silent, {Method: "ARP"}}, "Ping + ARP", "bad", 0},
		{[]Result{silent}, "Ping", "bad", 0},
		{[]Result{arp}, "ARP", "offline", 2},
	} {
		r := mergeGateway(Result{Group: "网关"}, tc.parts)
		if classify(defaults, []Result{r, {Group: "公网"}}) != tc.verdict || r.Method != tc.method || r.MS != tc.ms {
			t.Fatalf("%+v: %+v", tc, r)
		}
	}
}

func TestLegacyGatewaySettings(t *testing.T) {
	c := defaults
	if err := json.Unmarshal([]byte(`{"Normal":180,"Gateway":"192.168.105.1"}`), &c); err != nil || c.GatewayMethod != "auto" || c.Normal != 180 || c.validate() != nil {
		t.Fatal(c, err)
	}
	c.GatewayMethod = "invalid"
	if c.validate() == nil {
		t.Fatal("accepted invalid gateway mode")
	}
}
