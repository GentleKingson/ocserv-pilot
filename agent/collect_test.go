package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
)

func TestSamples(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/tun0/statistics", 0700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"ifindex": "9\n", "statistics/rx_bytes": "4294967297\n", "statistics/tx_bytes": "83\n"} {
		if err := os.WriteFile(dir+"/tun0/"+name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	// 按上游字段构造的单测输入，不是发行版实测记录。
	const input = `[{"State":"pre-auth"},
		{"ID":12,"Username":"a","State":"connected","Device":"gone","raw_connected_at":100},
		{"ID":13,"Username":"a","State":"connected","Device":"tun0","raw_connected_at":120,"raw_session_started_at":90}]`
	got, err := samples([]byte(input), dir)
	if err != nil || len(got) != 2 || got[0].ReadErr == nil || got[1].ReadErr != nil || got[1].ConnectedAt != 120 || got[1].IfIndex != 9 || got[1].Upload != 4294967297 || got[1].Download != 83 {
		t.Fatalf("samples: %+v, %v", got, err)
	}
	mixed := strings.Replace(input, "pre-auth", "future", 1)
	if rows, err := samples([]byte(mixed), dir); err != ocserv.ErrPartialUsers || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, bad := range []string{"null", "[", "[{}]", strings.ReplaceAll(input, "tun0", "../lo"), strings.ReplaceAll(input, "raw_connected_at", "time")} {
		if rows, err := samples([]byte(bad), dir); err == nil || rows != nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if rows, err := samples([]byte("[]"), dir); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("empty snapshot: %+v, %v", rows, err)
	}
}
