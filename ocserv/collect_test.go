package ocserv

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestIPv4Only(t *testing.T) {
	users, err := ParseUsers([]byte(`[
		{"ID":1,"Username":"a","Device":"tun0","State":"connected","raw_connected_at":123,"Remote IP":"192.0.2.1","IPv4":"10.0.0.2","IPv6":"2001:db8::1"},
		{"ID":2,"Username":"b","Device":"tun1","State":"connected","raw_connected_at":124,"Remote IP":"2001:db8::2","IPv6":{}}
	]`))
	if err != nil || len(users) != 2 || users[0].RemoteIP != "192.0.2.1" || users[0].IPv4 != "10.0.0.2" || users[1].RemoteIP != "" {
		t.Fatal(users, err)
	}
	data, err := json.Marshal(users)
	if err != nil || bytes.Contains(data, []byte("IPv6")) || bytes.Contains(data, []byte("2001:db8")) {
		t.Fatal(string(data), err)
	}
}

func TestConnectionDetail(t *testing.T) {
	// 按 occtl 源码构造，旧版 TX 可能出现两次，累计字节不能当作限速。
	const base = `[{"ID":1,"Username":"a","State":"connected","Device":"tun0","raw_connected_at":123,`
	for _, tc := range []struct {
		fields string
		want   *ConnectionDetail
	}{
		{`"User-Agent":"OpenConnect","Groupname":"staff","vhost":"vpn.test","MTU":"1400",
		"TLS ciphersuite":"TLS1.3","DTLS cipher":"AES","CSTP compression":"lzs","DTLS compression":"lz4",
		"Limit RX":"1.0 kB/s","Limit TX":"2.0 MB/s","TX":"1234"`,
			&ConnectionDetail{UserAgent: "OpenConnect", Group: "staff", VHost: "vpn.test", MTU: "1400",
				TLS: "TLS1.3", DTLS: "AES", CSTPCompression: "lzs", DTLSCompression: "lz4", LimitRX: "1.0 kB/s", LimitTX: "2.0 MB/s"}},
		{`"Limit RX":"500 bytes/sec","TX":"2.0 KB/sec","TX":"1234","MTU":[],"Groupname":"(none)"`,
			&ConnectionDetail{LimitRX: "500 bytes/sec", LimitTX: "2.0 KB/sec"}},
		{`"User-Agent":"` + strings.Repeat("a", 257) + `","MTU":"99999","DTLS cipher":{},"vhost":"bad\n","TX":"1234"`, nil},
	} {
		filtered, err := decodeUsers([]byte(base + tc.fields + `,"Cookie":"secret","Raw cookie":"secret","Full session":"secret","Session":"secret"}]`))
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(filtered)
		if err != nil || bytes.Contains(data, []byte("secret")) {
			t.Fatal("特权入口输出无效或包含会话凭据", err)
		}
		users, err := ParseUsers(data)
		if err != nil || len(users) != 1 || users[0].PID != 1 {
			t.Fatal(users, err)
		}
		got := users[0].Detail
		if !got.Valid() || (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Fatalf("got %+v, want %+v", got, tc.want)
		}
	}
	if (&ConnectionDetail{TLS: strings.Repeat("a", 257)}).Valid() {
		t.Fatal("超长详情通过校验")
	}
}
