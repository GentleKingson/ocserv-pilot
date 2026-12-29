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
	mu           sync.RWMutex
	latest       map[int64]Snapshot
	pendingRates map[int64]rateQueue
	rates        [rateWindow / rateInterval]ratePoint
	rateIndex    int
}

func NewNodes(db *sql.DB) *Nodes {
	return &Nodes{db: db, read: db, latest: make(map[int64]Snapshot), pendingRates: make(map[int64]rateQueue)}
}

type Snapshot struct {
	protocol.Heartbeat
	Received                   time.Time
	OnlineAt, StatusAt, BansAt time.Time
	BanList                    []ban
	InvalidBans                int
	CollectionFailed           bool
}

const offlineAfter = 30 * time.Second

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
	if err := n.db.QueryRow(`UPDATE nodes SET token_hash=? WHERE id=? RETURNING id`, hash, id).Scan(&id); err != nil {
		return "", err
	}
	return token, nil
}

func (n *Nodes) Revoke(id int64) error {
	ctx := context.Background()
	conn, err := n.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.QueryRowContext(ctx, `UPDATE nodes SET token_hash=NULL,last_heartbeat=NULL WHERE id=? RETURNING id`, id).Scan(&id); err != nil {
		return err
	}
	n.mu.Lock()
	delete(n.latest, id)
	delete(n.pendingRates, id)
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
