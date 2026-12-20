package agent

import (
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

func TestCommandRecovery(t *testing.T) {
	center, c, _ := setupSync(t)
	h := protocol.Heartbeat{Identity: c.id, Version: "test", NodeTime: 1, Ready: true}
	beat := func() protocol.Receipt {
		ack, err := c.post(t.Context(), "/agent/heartbeat", h)
		if err != nil {
			t.Fatal(err)
		}
		return ack
	}
	beat()
	for _, ttl := range []int{0, 1, 60, 60} {
		if _, err := center.db.Exec(`INSERT INTO commands(id,node_id,epoch_id,action,created_at,expires_at) VALUES(?,?,?,'{"Kind":"reload"}',unixepoch(),unixepoch()+?)`, uuid.NewString(), c.id.NodeID, c.id.EpochID, ttl); err != nil {
			t.Fatal(err)
		}
	}
	batch := beat().Commands
	if len(batch) != 2 {
		t.Fatal(batch)
	}
	var sent int
	if err := center.db.QueryRow("SELECT count(*) FROM commands WHERE sent=1").Scan(&sent); err != nil || sent != len(batch) {
		t.Fatal(sent, err)
	}
	late := time.Now().Add(-time.Minute)
	wrong := batch[0]
	wrong.EpochID = uuid.NewString()
	if c.execute(t.Context(), late, wrong) == nil {
		t.Fatal("wrong epoch accepted")
	}
	if err := c.execute(t.Context(), late, batch[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := c.db.Exec(`INSERT INTO commands(id,node_id,epoch_id) VALUES(?,?,?)`, batch[1].ID, c.id.NodeID, c.id.EpochID); err != nil {
		t.Fatal(err)
	}
	if err := c.recoverCommands(); err != nil {
		t.Fatal(err)
	}
	replayed := beat().Commands
	if len(replayed) != 2 {
		t.Fatal(replayed)
	}
	for _, cmd := range replayed {
		cmd.Action = ocserv.Action{Kind: "invalid"}
		if err := c.execute(t.Context(), late, cmd); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.results(&h); err != nil || len(h.Results) != 2 || h.Results[0].Code != "unknown" || h.Results[1].Code != "expired" {
		t.Fatal(err, h.Results)
	}
	h.Results = append(h.Results, protocol.Result{ID: uuid.NewString(), Code: "expired"})
	beat()
	if ids := beat().Confirmed; len(ids) != 2 {
		t.Fatal(ids)
	} else if err := c.confirmResults(h.Results, ids); err != nil {
		t.Fatal(err)
	}
	checkRows(t, center, "commands WHERE sent=0 AND result IS NULL", 2)
	checkRows(t, &ledger{db: c.db}, "commands WHERE confirmed=1", 2)
}

func TestCommandResultWriteFailure(t *testing.T) {
	_, c, _ := setupSync(t)
	cmd := protocol.Command{Identity: c.id, ID: uuid.NewString(), TTL: 1, Action: ocserv.Action{Kind: "reload"}}
	if _, err := c.db.Exec(`CREATE TRIGGER fail BEFORE UPDATE OF result ON commands BEGIN SELECT RAISE(ABORT,'fail'); END`); err != nil {
		t.Fatal(err)
	}
	if err := c.execute(t.Context(), time.Now().Add(-time.Minute), cmd); err == nil {
		t.Fatal("expected result write failure")
	}
	if _, err := c.db.Exec(`DROP TRIGGER fail`); err != nil {
		t.Fatal(err)
	}
	var h protocol.Heartbeat
	if err := c.results(&h); err != nil || len(h.Results) != 0 {
		t.Fatal("reported an unfinished command", h.Results, err)
	}
	h.Ready = true
	if err := c.results(&h); err != nil || len(h.Results) != 1 || h.Results[0] != (protocol.Result{ID: cmd.ID, Code: "unknown"}) {
		t.Fatal("missing unknown result", h.Results, err)
	}
	if err := c.confirmResults(h.Results, []string{cmd.ID}); err != nil {
		t.Fatal(err)
	}
	checkRows(t, &ledger{db: c.db}, "commands WHERE confirmed=1 AND result='unknown'", 1)
}
