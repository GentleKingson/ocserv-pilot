package ocserv

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/google/uuid"
)

func TestDisconnectSpool(t *testing.T) {
	for k, v := range map[string]string{"REASON": "disconnect", "ID": "17", "USERNAME": "a", "DEVICE": "tun0", "STATS_DURATION": "0", "STATS_BYTES_IN": "41", "STATS_BYTES_OUT": "79", "USER_AGENT": "not-for-spool"} {
		t.Setenv(k, v)
	}
	dir := t.TempDir()
	e, err := disconnectEvent()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uuid.Parse(e.EventID); err != nil {
		t.Fatal(err)
	}
	if err := e.write(dir, os.Getegid()); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != e.EventID+".json" {
		t.Fatalf("spool: %v, %v", files, err)
	}
	info, err := files[0].Info()
	if err != nil || info.Mode() != 0640 {
		t.Fatalf("mode: %v, %v", info, err)
	}
	data, err := os.ReadFile(dir + "/" + files[0].Name())
	var got Disconnect
	if err != nil || json.Unmarshal(data, &got) != nil || bytes.Contains(data, []byte("not-for-spool")) || got.EventID != e.EventID || got.Duration == nil || *got.Duration != 0 || got.Upload != 41 || got.Download != 79 {
		t.Fatalf("event: %s, %v", data, err)
	}
	if err := os.Unsetenv("STATS_DURATION"); err != nil {
		t.Fatal(err)
	}
	if next, err := disconnectEvent(); err != nil || next.Duration != nil || next.EventID == e.EventID {
		t.Fatalf("missing duration: %+v, %v", next, err)
	}
	t.Setenv("STATS_BYTES_IN", "-1")
	if _, err := disconnectEvent(); err == nil {
		t.Fatal("accepted negative byte count")
	}
}
