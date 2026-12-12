package ocserv

import "testing"

func TestExecutionTarget(t *testing.T) {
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
