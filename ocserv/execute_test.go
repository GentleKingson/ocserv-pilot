package ocserv

import "testing"

func TestExecutionTarget(t *testing.T) {
	for ip, want := range map[string]bool{"192.0.2.1": true, "2001:db8::1": false, "::ffff:192.0.2.1": false} {
		if decodeExecution([]byte(`{"Kind":"unban","Deadline":1,"IP":"`+ip+`"}`), new(Execution)) != want {
			t.Fatalf("unexpected unban validation for %s", ip)
		}
	}
	if !decodeExecution([]byte(`{ "Deadline": 1, "Kind": "reload" }`), new(Execution)) {
		t.Fatal("合法字段顺序被拒绝")
	}
	for _, data := range []string{`{"Kind":"reload","Kind":"reload"}`, `{"Kind":"reload","other":1}`, `{"Kind":"reload"} {}`} {
		if decodeExecution([]byte(data), new(Execution)) {
			t.Fatal(data)
		}
	}
	data := []byte(`[{"ID":47,"Username":"A","Device":"tun0","State":"connected","raw_connected_at":123}]`)
	a := Action{Kind: "disconnect", PID: 47, Username: "A", ConnectedAt: 123}
	if same, err := a.matches(data); err != nil || !same {
		t.Fatal(err)
	}
	a.ConnectedAt--
	if same, err := a.matches(data); err != nil || same {
		t.Fatal("reused PID", err)
	}
	for _, bad := range []Action{{Kind: "reload", PID: 1}, {Kind: "unban", IP: "fe80::1%eth0"}, {Kind: "unban", IP: "127.0.0.1/8"}, {Kind: "disconnect", Username: "A", PID: -1, ConnectedAt: 1}} {
		if bad.Valid() {
			t.Fatal(bad)
		}
	}
}
