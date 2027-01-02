package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

type Nodes struct {
	// 写操作持有唯一写连接直到发布快照。页面使用独立的 WAL 读连接。
	db, read     *sql.DB
	upgradeBase  string
	mu           sync.RWMutex
	nextCheck    time.Time
	newStable    string
	latest       map[int64]Snapshot
	pendingRates map[int64]rateQueue
}

func NewNodes(db *sql.DB) *Nodes {
	return &Nodes{db: db, read: db, latest: make(map[int64]Snapshot), pendingRates: make(map[int64]rateQueue)}
}

type Snapshot struct {
	protocol.Heartbeat
	Received                   time.Time
	OnlineAt, StatusAt, BansAt time.Time
	Service                    serviceStatus
	WaitingSince, RestartedAt  time.Time
	FailureDelta               *int64
	Interval                   int64
	BanList                    []ban
	InvalidBans                int
	CollectionFailed           bool
}

const offlineAfter = 30 * time.Second
const statusAfter = 90 * time.Second

type serviceStatus struct {
	Started, Uptime, Failures *int64
	ClockIssue                bool
}

// 只有连续收到的同一世代样本才能比较。普通心跳和解封后的补采不推进基线。
func (s *Snapshot) updateService(now time.Time, status *serviceStatus) {
	if s.Offline(now) || s.Ocserv != nil {
		s.WaitingSince = now
		s.FailureDelta, s.RestartedAt = nil, time.Time{}
	}
	if status == nil || *status == (serviceStatus{}) {
		return
	}
	prev, previousAt := s.Service, s.StatusAt
	gap := now.Sub(previousAt)
	s.Service, s.StatusAt, s.FailureDelta = *status, now, nil
	if gap >= statusAfter || s.WaitingSince.After(previousAt) {
		s.RestartedAt = time.Time{}
		return
	}
	if prev.Started == nil || status.Started == nil || prev.ClockIssue || status.ClockIssue {
		return
	}
	switch {
	case *status.Started < *prev.Started:
		s.Service.ClockIssue = true
	case *status.Started > *prev.Started:
		if status.Uptime != nil && prev.Uptime != nil && *status.Started >= *prev.Started+*prev.Uptime {
			s.RestartedAt = now
		} else {
			s.Service.ClockIssue = true
		}
	case prev.Failures != nil && status.Failures != nil && *status.Failures >= *prev.Failures:
		delta := *status.Failures - *prev.Failures
		s.FailureDelta, s.Interval = &delta, int64(gap.Round(time.Second).Seconds())
	}
}

func (s Snapshot) BansFresh(now time.Time) bool {
	return !s.Offline(now) && !s.BansAt.Before(s.WaitingSince) && now.Sub(s.BansAt) < statusAfter
}

func (s Snapshot) Offline(now time.Time) bool {
	return s.Received.IsZero() || now.Sub(s.Received) >= offlineAfter
}

func (n *Nodes) Latest(id int64) Snapshot {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.latest[id]
}

func issue() (string, []byte) {
	var b [32]byte
	rand.Read(b[:])
	token := base64.RawURLEncoding.EncodeToString(b[:])
	hash := sha256.Sum256([]byte(token))
	return token, hash[:]
}

func (n *Nodes) Create(name string) (int64, string, error) {
	if strings.TrimSpace(name) == "" {
		return 0, "", errors.New("节点名称为空")
	}
	token, hash := issue()
	var id int64
	if err := n.db.QueryRow(`INSERT INTO nodes(name,token_hash) VALUES(?,?) RETURNING id`, name, hash).Scan(&id); err != nil {
		return 0, "", err
	}
	return id, token, nil
}

func (n *Nodes) Rotate(id int64) (string, error) {
	token, hash := issue()
	if err := n.changeToken(id, hash); err != nil {
		return "", err
	}
	return token, nil
}

func (n *Nodes) Revoke(id int64) error {
	return n.changeToken(id, nil)
}

func (n *Nodes) changeToken(id int64, hash []byte) error {
	ctx := context.Background()
	conn, err := n.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := tx.QueryRow(`UPDATE nodes SET token_hash=?1,last_heartbeat=CASE WHEN ?1 IS NOT NULL THEN last_heartbeat END WHERE id=?2 RETURNING id`, hash, id).Scan(&id); err != nil {
		return err
	}
	// 停止投递及重发。已启动的单元仍可在新凭据生效后补报结果。
	if _, err := tx.Exec(`UPDATE commands SET expires_at=unixepoch() WHERE node_id=? AND result IS NULL
 AND expires_at>unixepoch() AND coalesce(json_extract(action,'$.InstallOcserv'),json_extract(action,'$.Configure'),json_extract(action,'$.Tuner')) IS NOT NULL`, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	n.mu.Lock()
	if hash == nil || n.latest[id].Ocserv != nil {
		delete(n.latest, id)
	} else if s := n.latest[id]; s.First != nil || s.Tuner != nil {
		s.First = nil
		s.Tuner = nil
		n.latest[id] = s
	}
	if hash == nil {
		delete(n.pendingRates, id)
	}
	n.mu.Unlock()
	return nil
}

func (n *Nodes) Confirm(id int64, epoch string) error {
	ctx := context.Background()
	conn, err := n.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`UPDATE node_epochs SET state='retired' WHERE node_id=? AND state='current'`, id); err != nil {
		return err
	}
	if err = tx.QueryRow(`UPDATE node_epochs SET state='current' WHERE node_id=? AND epoch_id=? AND state='pending' RETURNING node_id`, id, epoch).Scan(&id); err != nil {
		return err
	}
	if _, err = tx.Exec(`UPDATE nodes SET last_heartbeat=NULL,version=NULL,clock_offset_seconds=NULL,clock_rtt_seconds=NULL WHERE id=?`, id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	n.mu.Lock()
	delete(n.latest, id)
	n.pendingRates[id] = rateQueue{}
	n.mu.Unlock()
	return nil
}

var unauthorized = errors.New("节点认证失败")
var wrongEpoch = errors.New("世代待确认或已退休")

func validBearer(auth string) bool {
	token, ok := strings.CutPrefix(auth, "Bearer ")
	if !ok || len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(raw) == 32
}

func authorize(tx *sql.Tx, id protocol.Identity, auth string, register bool) error {
	token, ok := strings.CutPrefix(auth, "Bearer ")
	hash := sha256.Sum256([]byte(token))
	var stored []byte
	err := tx.QueryRow(`SELECT token_hash FROM nodes WHERE id=?`, id.NodeID).Scan(&stored)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if !ok || subtle.ConstantTimeCompare(stored, hash[:]) != 1 {
		return unauthorized
	}
	if register {
		_, err = tx.Exec(`INSERT INTO node_epochs(node_id,epoch_id,state) VALUES(?,?,
            CASE WHEN EXISTS(SELECT 1 FROM node_epochs WHERE node_id=?) THEN 'pending' ELSE 'current' END)
            ON CONFLICT(node_id,epoch_id) DO NOTHING`, id.NodeID, id.EpochID, id.NodeID)
		if err != nil {
			return err
		}
	}
	var current bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM node_epochs WHERE node_id=? AND epoch_id=? AND state='current')`, id.NodeID, id.EpochID).Scan(&current); err != nil {
		return err
	}
	if !current {
		return wrongEpoch
	}
	return nil
}
