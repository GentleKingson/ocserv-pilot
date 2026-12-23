package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/GentleKingson/ocserv-pilot/ocserv"
	"github.com/GentleKingson/ocserv-pilot/protocol"

	"github.com/google/uuid"
)

type ban struct {
	IP    string
	Score int
}

func parseBans(data json.RawMessage) ([]ban, int, error) {
	if data == nil {
		return nil, 0, nil
	}
	var rows []json.RawMessage
	if json.Unmarshal(data, &rows) != nil || rows == nil {
		return nil, 0, invalid
	}
	var list []ban
	for _, row := range rows {
		var b ban
		if json.Unmarshal(row, &b) != nil {
			continue
		}
		ip, err := netip.ParseAddr(b.IP)
		if err != nil || ip.Zone() != "" {
			continue
		}
		b.IP = ip.String()
		list = append(list, b)
	}
	return list, len(rows) - len(list), nil
}

func (s Snapshot) GroupKey(user string) string {
	var ids []string
	for _, u := range s.Online {
		if u.Username == user {
			ids = append(ids, u.SessionID)
		}
	}
	slices.Sort(ids)
	h := sha256.New()
	for _, id := range ids {
		fmt.Fprint(h, id)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (s Snapshot) targets(f url.Values, now time.Time) ([]ocserv.Action, error) {
	if s.Offline(now) || s.EpochID != f.Get("epoch") {
		return nil, badInput
	}
	switch f.Get("action") {
	case "reload":
		return []ocserv.Action{{Kind: "reload"}}, nil
	case "unban":
		if now.Sub(s.BansAt) >= 90*time.Second || f.Get("snapshot") != strconv.FormatInt(s.BansAt.UnixNano(), 10) {
			return nil, badInput
		}
		for _, b := range s.BanList {
			if b.IP == f.Get("ip") {
				return []ocserv.Action{{Kind: "unban", IP: b.IP}}, nil
			}
		}
	case "disconnect", "user":
		if s.CollectionFailed || now.Sub(s.OnlineAt) >= 30*time.Second {
			return nil, badInput
		}
		for _, selected := range s.Online {
			if selected.SessionID != f.Get("session") {
				continue
			}
			group := f.Get("action") == "user"
			if group && (s.Partial || s.GroupKey(selected.Username) != f.Get("group")) {
				return nil, badInput
			}
			var actions []ocserv.Action
			for _, u := range s.Online {
				if u.SessionID == selected.SessionID || group && u.Username == selected.Username {
					actions = append(actions, ocserv.Action{Kind: "disconnect", PID: u.PID, Username: u.Username, ConnectedAt: u.ConnectedAt})
				}
			}
			return actions, nil
		}
	}
	return nil, badInput
}

func (n *Nodes) enqueue(f url.Values) error {
	id, err := strconv.ParseInt(f.Get("id"), 10, 64)
	if err != nil {
		return badInput
	}
	tx, err := n.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	s := n.Latest(id)
	actions, err := s.targets(f, now)
	if err != nil {
		return err
	}
	for _, a := range actions {
		if !a.Valid() {
			return badInput
		}
		data, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if a.Kind == "unban" {
			var pending bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM commands WHERE node_id=? AND epoch_id=?
                AND result IS NULL AND expires_at>? AND action=?)`, id, s.EpochID, now.Unix(), string(data)).Scan(&pending); err != nil {
				return err
			}
			if pending {
				return badInput
			}
		}
		if _, err = tx.Exec(`INSERT INTO commands(id,node_id,epoch_id,action,created_at,expires_at) VALUES(?,?,?,?,?,?)`, uuid.NewString(), id, s.EpochID, string(data), now.Unix(), now.Unix()+60); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func exchange(tx *sql.Tx, h protocol.Heartbeat, ack *protocol.Receipt, unbanned map[string]bool) error {
	for _, r := range h.Results {
		var ip string
		err := tx.QueryRow(`UPDATE commands SET result=? WHERE id=? AND node_id=? AND epoch_id=? AND sent=1 AND result IS NULL
            RETURNING coalesce(json_extract(action,'$.IP'),'')`, r.Code, r.ID, h.NodeID, h.EpochID).Scan(&ip)
		if err == sql.ErrNoRows {
			// 重传只确认，不能用上一次解封的结果清掉同 IP 的新封禁。
			err = tx.QueryRow(`SELECT 1 FROM commands WHERE id=? AND node_id=? AND epoch_id=? AND sent=1 AND result=?`, r.ID, h.NodeID, h.EpochID, r.Code).Scan(new(int))
		}
		if err == sql.ErrNoRows {
			// 中心可能已清理 90 天前的命令。只确认匹配的结果，不阻断心跳。
			continue
		}
		if err != nil {
			return err
		}
		if r.Code == "success" && ip != "" {
			unbanned[ip] = true
		}
		ack.Confirmed = append(ack.Confirmed, r.ID)
	}
	if !h.Ready {
		return nil
	}
	// 向上取整当前时间，等价于向下取整剩余秒数。Agent 从请求发起时扣除在途耗时。
	now := time.Now()
	base := now.Unix()
	if now.Nanosecond() != 0 {
		base++
	}
	rows, err := tx.Query(`UPDATE commands SET sent=1 WHERE id IN (
 SELECT id FROM commands WHERE node_id=? AND epoch_id=? AND result IS NULL
 AND expires_at BETWEEN ? AND ? ORDER BY expires_at,rowid LIMIT ?)
 RETURNING id,action,expires_at-?`, h.NodeID, h.EpochID, base+1, base+60, protocol.BatchSize, base)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		c := protocol.Command{Identity: h.Identity}
		var data string
		if err = rows.Scan(&c.ID, &data, &c.TTL); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(data), &c.Action); err != nil {
			return err
		}
		ack.Commands = append(ack.Commands, c)
	}
	return rows.Err()
}

type commandView struct {
	ocserv.Action
	ID, Name        string
	NodeID, Created int64
	commandOutcome
}

type commandOutcome struct{ Status, Detail, Tone string }

var outcomes = map[string]commandOutcome{
	"success":      {"成功", "", "fresh"},
	"failed":       {"失败", "occtl 执行失败", "danger"},
	"expired":      {"已过期", "", ""},
	"changed":      {"已跳过", "目标连接已变化", "danger"},
	"query_failed": {"失败", "无法复核目标连接", "danger"},
	"rejected":     {"已拒绝", "参数或有效期无效", "danger"},
	"unknown":      {"状态未知", "请人工核对节点状态", "partial"},
	"pending":      {"排队中", "", "waiting"},
	"sent":         {"已下发", "等待结果", "waiting"},
	"retired":      {"已失效", "节点世代已变更", ""},
}

func (p *page) operations(db *sql.DB, query url.Values) error {
	for i := range p.Nodes {
		v := &p.Nodes[i]
		v.BansFresh = !v.Offline(p.Now) && p.Now.Sub(v.BansAt) < 90*time.Second
	}
	offset := 0
	if query.Has("offset") {
		var err error
		offset, err = strconv.Atoi(query.Get("offset"))
		if err != nil || offset < 0 || offset > 1<<31 {
			return badInput
		}
	}
	rows, err := db.Query(`SELECT c.id,c.node_id,n.name,c.created_at,c.action,coalesce(c.result,CASE
 WHEN c.sent AND (c.expires_at<=unixepoch() OR e.state='retired') THEN 'unknown'
 WHEN e.state='retired' THEN 'retired' WHEN c.expires_at<=unixepoch() THEN 'expired'
 WHEN c.sent THEN 'sent' ELSE 'pending' END)
 FROM commands c JOIN nodes n ON n.id=c.node_id JOIN node_epochs e USING(node_id,epoch_id)
 ORDER BY c.created_at DESC,c.rowid DESC LIMIT 51 OFFSET ?`, offset)
	if err != nil {
		return err
	}
	defer rows.Close()
	if offset > 0 {
		p.Prev = fmt.Sprintf("?offset=%d", max(0, offset-50))
	}
	for rows.Next() {
		if len(p.Commands) == 50 {
			p.Next = fmt.Sprintf("?offset=%d", offset+50)
			break
		}
		var v commandView
		var data, code string
		if err = rows.Scan(&v.ID, &v.NodeID, &v.Name, &v.Created, &data, &code); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(data), &v.Action); err != nil {
			return err
		}
		v.commandOutcome = outcomes[code]
		p.Commands = append(p.Commands, v)
	}
	return rows.Err()
}
