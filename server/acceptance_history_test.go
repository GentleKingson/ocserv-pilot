package server

import (
	"net/url"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

func TestAcceptanceViews(t *testing.T) {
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
	b := protocol.Batch{Identity: protocol.Identity{NodeID: id, EpochID: uuid.NewString()}}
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
	if *p.Today != (volume{"", 2_000_000, 16}) || *p.Month != (volume{"", 102_000_000, 25}) {
		t.Fatal("incorrect day or month totals after late credit")
	}
	for link, want := range map[string]*volume{p.TodayURL: p.Today, p.MonthURL: p.Month} {
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.history(db, u.Query()); err != nil || p.PeriodTotal() == nil || *p.PeriodTotal() != *want {
			t.Fatal("overview and traffic totals differ", link, err, p.PeriodTotal())
		}
	}
	for group, want := range map[string][]bucket{
		"hour": {
			{volume{"2026-02-02 00:00", 2_000_000, 16}, at.Unix(), at.Unix() + 3600},
			{volume{"2026-02-01 23:00", 100_000_000, 9}, at.Unix() - 3600, at.Unix()},
		},
		"day": {
			{volume{"2026-02-02", 2_000_000, 16}, at.Unix(), at.AddDate(0, 0, 1).Unix()},
			{volume{"2026-02-01", 100_000_000, 9}, at.AddDate(0, 0, -1).Unix(), at.Unix()},
		},
		"month": {
			{volume{"2026-02", 102_000_000, 25}, time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC).Unix(), time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC).Unix()},
		},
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
	now := time.Now()
	s := Snapshot{Received: now, OnlineAt: now}
	s.EpochID = uuid.NewString()
	for i := range 2 {
		s.Online = append(s.Online, protocol.OnlineUser{SessionID: uuid.NewString(), User: ocserv.User{PID: 7 + i, Username: "A", ConnectedAt: 100}})
	}
	f := url.Values{"action": {"user"}, "epoch": {s.EpochID}, "session": {s.Online[0].SessionID}, "group": {s.GroupKey("A")}}
	selected, err := s.targets(f, now)
	if err != nil || len(selected) != 2 {
		t.Fatal("initial selection", err)
	}
	s.Online[1].SessionID = uuid.NewString()
	s.Online[1].ConnectedAt++
	if actions, err := s.targets(f, now); err != badInput || len(actions) != 0 || selected[1].ConnectedAt != 100 {
		t.Fatal("stale selection included replacement session")
	}
}
