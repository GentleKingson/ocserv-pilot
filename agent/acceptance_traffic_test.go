package agent

import (
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

func TestAcceptanceTraffic(t *testing.T) {
	t.Run("Settlement", TestTrafficSettlement)
	t.Run("SpoolRestart", TestTrafficSpoolRestart)
	t.Run("LostAck", TestSyncHistory)
	t.Run("Rotation", TestSyncEpoch)

	center, c, _ := setupSync(t)
	ctx := t.Context()
	now := time.Now().UTC()
	midnight := now.Truncate(24*time.Hour).AddDate(0, 0, -8).Unix()
	l, err := startLedger(c.db, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	s := Sample{User: ocserv.User{PID: 7, Username: "A", Device: "tun0", ConnectedAt: midnight - 20}, IfIndex: 3, Upload: 100_000_000, Download: 9}
	if err = l.sample(time.Unix(midnight-10, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	s.Upload, s.Download = 102_000_000, 12
	if err = l.sample(time.Unix(midnight+10, 0), []Sample{s}); err != nil {
		t.Fatal(err)
	}
	for _, offset := range []int64{20, 30, 80} {
		if err = l.sample(time.Unix(midnight+offset, 0), nil); err != nil {
			t.Fatal(err)
		}
	}
	checkRows(t, l, "session_audits WHERE reason='missing'", 1)
	checkRows(t, l, "traffic_hourly WHERE acked_revision=0", 2)
	if _, err = c.post(ctx, "/agent/heartbeat", protocol.Heartbeat{Identity: c.id, Version: "test", NodeTime: now.Unix()}); err != nil {
		t.Fatal(err)
	}
	old, err := c.pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.syncHistory(ctx); err != nil {
		t.Fatal(err)
	}
	checkRows(t, l, "session_audits", 0)
	checkRows(t, l, "traffic_hourly WHERE acked_revision=1", 2)
	e := ocserv.Disconnect{EventID: uuid.NewString(), PID: 7, Username: "A", Device: "tun0", OccurredAt: midnight + 15, Duration: new(int64(35)), Upload: 99_000_000, Download: 25}
	for range 2 {
		if err = l.settle(e); err != nil {
			t.Fatal(err)
		}
		if err = c.syncHistory(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = c.post(ctx, "/agent/history", old); err != nil {
		t.Fatal(err)
	}
	for _, db := range []*ledger{l, center} {
		checkRows(t, db, "traffic_hourly", 2)
		for _, want := range [][4]int64{{midnight - 3600, 100_000_000, 9, 1}, {midnight, 2_000_000, 16, 2}} {
			var up, down, rev int64
			err = db.db.QueryRow(`SELECT upload_bytes,download_bytes,revision FROM traffic_hourly WHERE hour_start=?`, want[0]).Scan(&up, &down, &rev)
			if err != nil || up != want[1] || down != want[2] || rev != want[3] {
				t.Fatalf("hour=%d up=%d down=%d revision=%d: %v", want[0], up, down, rev, err)
			}
		}
	}
	checkRows(t, l, "traffic_hourly WHERE acked_revision=revision", 2)
	checkRows(t, center, "session_audits", 1)
	checkRows(t, center, `session_audits WHERE revision=2 AND json_extract(detail,'$.Reason')='late'
		AND json_extract(detail,'$.DiffUp')=-3000000 AND json_extract(detail,'$.DiffDown')=13 AND json_extract(detail,'$.Mismatch')=1`, 1)
}
