package server

import (
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"
)

func TestAcceptanceViews(t *testing.T) {
	t.Run("MonthBoundary", TestDashboardHistory)
	db, err := OpenDB(filepath.Join(t.TempDir(), "center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	n := NewNodes(db)
	id, token, err := n.Create("test")
	if err != nil {
		t.Fatal(err)
	}
	b := protocol.Batch{Identity: protocol.Identity{NodeID: id, EpochID: uuid.NewV4().String()}}
	auth := "Bearer " + token
	at := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	h := protocol.Heartbeat{Identity: b.Identity, NodeTime: at.Unix(), Version: "test"}
	if err = n.heartbeat(t.Context(), auth, h, new(protocol.Receipt)); err != nil {
		t.Fatal(err)
	}
	prev := protocol.Hour{HourKey: protocol.HourKey{Username: "A", HourStart: at.Unix() - 3600, Revision: 1}, Upload: 100_000_000, Download: 9}
	old := protocol.Hour{HourKey: protocol.HourKey{Username: "A", HourStart: at.Unix(), Revision: 1}, Upload: 2_000_000, Download: 3}
	late := old
	late.Revision, late.Download = 2, 16
	for _, hours := range [][]protocol.Hour{{prev, old}, {late}, {late}, {old}} {
		b.Hours = hours
		if err = n.history(t.Context(), auth, b, new(protocol.Receipt)); err != nil {
			t.Fatal(err)
		}
	}
	p := page{Now: at, Path: "/traffic"}
	if err = p.overview(db); err != nil {
		t.Fatal(err)
	}
	if *p.Today != (volume{"", 2_000_000, 16}) || *p.Month != (volume{"", 102_000_000, 25}) || *p.Trend[22] != (volume{"", 100_000_000, 9}) || *p.Trend[23] != *p.Today {
		t.Fatal("incorrect day, month or hourly totals after late credit")
	}
	for group, want := range map[string][]volume{
		"hour":  {{"2026-02-02 00:00", 2_000_000, 16}, {"2026-02-01 23:00", 100_000_000, 9}},
		"day":   {{"2026-02-02", 2_000_000, 16}, {"2026-02-01", 100_000_000, 9}},
		"month": {{"2026-02", 102_000_000, 25}},
	} {
		if err = p.history(db, url.Values{"group": {group}}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.Periods, want) || !slices.Equal(p.Ranking, []volume{{"A", 102_000_000, 25}}) {
			t.Fatalf("%s: incorrect periods or ranking", group)
		}
	}
}

func TestAcceptanceTargets(t *testing.T) {
	t.Run("Enqueue", TestAdmin)
	now := time.Now()
	s := Snapshot{Received: now, OnlineAt: now}
	s.EpochID = uuid.NewV4().String()
	for i := range 2 {
		s.Online = append(s.Online, protocol.OnlineUser{SessionID: uuid.NewV4().String(), User: ocserv.User{PID: 7 + i, Username: "A", ConnectedAt: 100}})
	}
	f := url.Values{"action": {"user"}, "epoch": {s.EpochID}, "session": {s.Online[0].SessionID}, "group": {s.GroupKey("A")}}
	selected, err := s.targets(f, now)
	if err != nil || len(selected) != 2 {
		t.Fatal("initial selection", err)
	}
	s.Online[1].SessionID = uuid.NewV4().String()
	s.Online[1].ConnectedAt++
	if actions, err := s.targets(f, now); err != badInput || len(actions) != 0 || selected[1].ConnectedAt != 100 {
		t.Fatal("stale selection included replacement session")
	}
}
