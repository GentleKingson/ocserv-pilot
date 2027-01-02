package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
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
	rows, err := ocserv.BanRows(data)
	if err != nil {
		return nil, 0, invalid
	}
	var list []ban
	for _, row := range rows {
		var b ban
		if json.Unmarshal(row, &b) != nil || ocserv.IPv4Address(b.IP) == "" {
			continue
		}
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
	if s.Offline(now) || s.Ocserv != nil || s.EpochID != f.Get("epoch") {
		return nil, badInput
	}
	switch f.Get("action") {
	case "reload":
		return []ocserv.Action{{Kind: "reload"}}, nil
	case "unban":
		if !s.BansFresh(now) || f.Get("snapshot") != strconv.FormatInt(s.BansAt.UnixNano(), 10) {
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
	kind := f.Get("action")
	switch kind {
	case "upgrade", "install_ocserv", "preview_ocserv", "start_ocserv", "enable_ocserv", "install_tuner", "diagnose_tuner", "preview_tuner":
		if s.Offline(now) || f.Get("epoch") != s.EpochID {
			return badInput
		}
		var action any
		excludeReload := kind != "upgrade" && kind != "install_ocserv"
		switch kind {
		case "install_tuner", "diagnose_tuner", "preview_tuner":
			t := protocol.TunerTask{Step: strings.TrimSuffix(kind, "_tuner"), Version: f.Get("version")}
			if t.Step == "preview" {
				t.Mode, t.Module = f.Get("mode"), f.Get("module")
				for key, dst := range map[string]*int{"download": &t.Download, "upload": &t.Upload, "rtt": &t.RTT, "clients": &t.Clients} {
					*dst, err = strconv.Atoi(f.Get(key))
					if err != nil {
						return badInput
					}
				}
			}
			if !t.Valid() || !s.Tuner.Allows(t.Step, t.Module) || t.Step == "install" && f.Get("confirmed") != "yes" {
				return badInput
			}
			action = map[string]protocol.TunerTask{"Tuner": t}
		case "upgrade":
			target := upgradeTarget(s.Heartbeat)
			if target == "" || f.Get("version") != target {
				return badInput
			}
			action = map[string]string{"Upgrade": target}
		case "install_ocserv":
			target := installTarget(s.Ocserv)
			if target == "" || f.Get("version") != target {
				return badInput
			}
			action = map[string]string{"InstallOcserv": target, "Platform": s.Ocserv.Platform, "Arch": s.Ocserv.Arch}
		default:
			c := protocol.Configure{Step: strings.TrimSuffix(kind, "_ocserv"), Ref: f.Get("ref")}
			if c.Step == "preview" {
				cfg := &protocol.FirstConfig{Domain: strings.TrimSpace(f.Get("domain")), Certificate: strings.TrimSpace(f.Get("certificate")), Pool: strings.TrimSpace(f.Get("pool")),
					DNS: strings.Fields(f.Get("dns")), Routes: strings.Fields(f.Get("routes")), FullTunnel: f.Get("mode") == "full"}
				if cfg.FullTunnel && f.Get("full_confirmed") != "yes" || !cfg.FullTunnel && f.Get("mode") != "split" {
					return badInput
				}
				for key, dst := range map[string]*int{"port": &cfg.Port, "max_clients": &cfg.MaxClients, "max_same": &cfg.MaxSame} {
					*dst, err = strconv.Atoi(f.Get(key))
					if err != nil {
						return badInput
					}
				}
				c.Config = cfg
			} else if f.Get("confirmed") != "yes" || s.CollectionFailed {
				return badInput
			}
			if !c.Valid() || !s.AllowsConfigure(c.Step, c.Ref) {
				return badInput
			}
			action = map[string]protocol.Configure{"Configure": c}
		}
		data, err := json.Marshal(action)
		if err != nil {
			return err
		}
		// 60 秒只限制启动。临时服务接管后，给安装和重启留出 15 分钟。
		err = tx.QueryRow(`INSERT INTO commands(id,node_id,epoch_id,action,created_at,expires_at)
 SELECT ?1,?2,?3,?4,?5,?5+60 WHERE NOT EXISTS (
 SELECT 1 FROM commands WHERE node_id=?2 AND epoch_id=?3 AND result IS NULL
 AND (coalesce(json_extract(action,'$.Upgrade'),json_extract(action,'$.InstallOcserv'),json_extract(action,'$.Configure'),json_extract(action,'$.Tuner')) IS NOT NULL
      OR (?7 AND json_extract(action,'$.Kind')='reload'))
 AND (expires_at>?5 OR (sent AND created_at+900>?5)))
 AND (NOT ?6 OR NOT EXISTS (SELECT 1 FROM node_epochs WHERE node_id=?2 AND state='pending')) RETURNING id`,
			uuid.NewString(), id, s.EpochID, string(data), now.Unix(), kind != "upgrade", excludeReload).Scan(new(string))
		if err == sql.ErrNoRows {
			return badInput
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	}
	actions, err := s.targets(f, now)
	if err != nil {
		return err
	}
	if kind == "reload" {
		var busy bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM commands WHERE node_id=? AND epoch_id=? AND result IS NULL
 AND coalesce(json_extract(action,'$.Configure'),json_extract(action,'$.Tuner')) IS NOT NULL AND (expires_at>? OR (sent AND created_at+900>?)))`, id, s.EpochID, now.Unix(), now.Unix()).Scan(&busy); err != nil {
			return err
		}
		if busy {
			return badInput
		}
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
	var setup protocol.OcservSetup
	if h.Ocserv != nil {
		setup = *h.Ocserv
	}
	for _, r := range h.Results {
		var ip string
		var task []byte
		var report *string
		if r.Report != nil {
			data, err := json.Marshal(r.Report)
			if err != nil {
				return err
			}
			report = new(string(data))
		}
		proof := setup
		if r.Installed != nil {
			proof = *r.Installed
		}
		installed := ""
		if proof.PackageVersion != "" && proof.PackageVersion == proof.ExpectedVersion() && (r.Installed != nil || proof.State == "installed") && proof.RunningID == "" {
			installed = protocol.OcservRelease
		}
		// 断网期间可能又换了版本。等待期内保留原任务，超时后只确认收件，不认定升级成功。
		err := tx.QueryRow(`UPDATE commands SET result=CASE
            WHEN ?1='success' AND 'v'||json_extract(action,'$.Upgrade') != ?5 THEN 'unknown' ELSE ?1 END, tuner_report=?9
            WHERE id=?2 AND node_id=?3 AND epoch_id=?4 AND sent=1 AND result IS NULL
            AND (?1 != 'success' OR json_extract(action,'$.Upgrade') IS NULL OR 'v'||json_extract(action,'$.Upgrade')=?5
                 OR created_at+900<=unixepoch())
            AND (?1 != 'success' OR json_extract(action,'$.InstallOcserv') IS NULL OR
                 (json_extract(action,'$.InstallOcserv')=?6 AND json_extract(action,'$.Platform')=?7 AND json_extract(action,'$.Arch')=?8))
            RETURNING coalesce(json_extract(action,'$.IP'),''),json_extract(action,'$.Tuner')`, r.Code, r.ID, h.NodeID, h.EpochID, h.Version, installed, proof.Platform, proof.Arch, report).Scan(&ip, &task)
		if err == nil && (task != nil || r.Report != nil) {
			var t protocol.TunerTask
			if json.Unmarshal(task, &t) != nil || !t.Valid() || !r.ValidTunerResult(t) {
				return invalid
			}
		}
		if err == sql.ErrNoRows {
			// 重传只确认，不能用上一次解封的结果清掉同 IP 的新封禁。
			err = tx.QueryRow(`SELECT 1 FROM commands WHERE id=?1 AND node_id=?2 AND epoch_id=?3 AND sent=1
                AND (result=?4 OR (result='unknown' AND ?4='success' AND json_extract(action,'$.Upgrade') IS NOT NULL
                     AND created_at+900<=unixepoch()))`, r.ID, h.NodeID, h.EpochID, r.Code).Scan(new(int))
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
	var ref string
	if h.First != nil {
		ref = h.First.ID
	}
	rows, err := tx.Query(`UPDATE commands SET sent=1 WHERE id IN (
 SELECT id FROM commands WHERE node_id=? AND epoch_id=? AND result IS NULL
 AND instr(coalesce(json_extract(action,'$.IP'),''),':')=0
 AND CASE WHEN json_extract(action,'$.InstallOcserv') IS NOT NULL THEN
     json_extract(action,'$.InstallOcserv')=? AND json_extract(action,'$.Platform')=? AND json_extract(action,'$.Arch')=?
     AND NOT EXISTS (SELECT 1 FROM node_epochs WHERE node_id=? AND state='pending')
     WHEN json_extract(action,'$.Configure') IS NOT NULL THEN
       NOT EXISTS (SELECT 1 FROM node_epochs WHERE node_id=? AND state='pending') AND
       CASE json_extract(action,'$.Configure.Step') WHEN 'preview' THEN ? WHEN 'start' THEN ? AND json_extract(action,'$.Configure.Ref')=?
         WHEN 'enable' THEN ? AND json_extract(action,'$.Configure.Ref')=? ELSE 0 END
     WHEN json_extract(action,'$.Tuner') IS NOT NULL THEN
       NOT EXISTS (SELECT 1 FROM node_epochs WHERE node_id=? AND state='pending') AND json_extract(action,'$.Tuner.Version')=? AND
       CASE json_extract(action,'$.Tuner.Step') WHEN 'install' THEN ? WHEN 'diagnose' THEN ? WHEN 'preview' THEN
         CASE json_extract(action,'$.Tuner.Module') WHEN 'ocserv' THEN ? WHEN 'transport' THEN ? ELSE 0 END ELSE 0 END
     WHEN json_extract(action,'$.Upgrade') IS NOT NULL THEN json_extract(action,'$.Upgrade')=? ELSE ? END
 AND expires_at BETWEEN ? AND ? ORDER BY expires_at,rowid LIMIT ?)
 RETURNING id,action,expires_at-?`,
		h.NodeID, h.EpochID, installTarget(h.Ocserv), setup.Platform, setup.Arch, h.NodeID,
		h.NodeID, h.AllowsConfigure("preview", ""), h.AllowsConfigure("start", ref), ref, h.AllowsConfigure("enable", ref), ref,
		h.NodeID, protocol.TunerRelease, h.Tuner.Allows("install", ""), h.Tuner.Allows("diagnose", ""), h.Tuner.Allows("preview", "ocserv"), h.Tuner.Allows("preview", "transport"),
		upgradeTarget(h), h.Ocserv == nil, base+1, base+60, protocol.BatchSize, base)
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
		var action commandAction
		if err = json.Unmarshal([]byte(data), &action); err != nil {
			return err
		}
		c.Action, c.Upgrade, c.InstallOcserv, c.Configure = action.Action, action.Upgrade, action.InstallOcserv, action.Configure
		c.Tuner = action.Tuner
		ack.Commands = append(ack.Commands, c)
	}
	return rows.Err()
}

func installTarget(s *protocol.OcservSetup) string {
	if s != nil && s.State == "" && s.RunningID == "" && s.PackageVersion == "" && s.InstallTarget == protocol.OcservRelease && s.ExpectedVersion() != "" {
		return s.InstallTarget
	}
	return ""
}

func upgradeTarget(h protocol.Heartbeat) string {
	if h.CanUpgrade && (h.Ocserv == nil || h.Ocserv.RunningID == "") && protocol.NewerRelease(releaseVersion, h.Version) {
		return releaseVersion
	}
	return ""
}

type commandAction struct {
	ocserv.Action
	Upgrade, InstallOcserv string
	Configure              *protocol.Configure
	Tuner                  *protocol.TunerTask
}

type commandView struct {
	commandAction
	ID, Name        string
	NodeID, Created int64
	commandOutcome
}

type commandOutcome struct{ Status, Detail, Tone string }

var outcomes = map[string]commandOutcome{
	"signature_invalid":   {"已阻止", "Tuner 发布清单签名无效", "danger"},
	"recovery_missing":    {"已阻止", "恢复保护未就绪，请检查 systemd 单元和启动保护", "danger"},
	"tuner_busy":          {"已阻止", "请核对节点维护任务和 Tuner 事务状态", "partial"},
	"tuner_failed":        {"失败", "请检查 Tuner 采样和节点日志", "danger"},
	"tuner_invalid":       {"已阻止", "请核对 Tuner 版本和文件权限", "danger"},
	"success":             {"成功", "", "fresh"},
	"failed":              {"失败", "occtl 执行失败", "danger"},
	"expired":             {"已过期", "", ""},
	"changed":             {"已跳过", "目标连接已变化", "danger"},
	"query_failed":        {"失败", "无法复核目标连接", "danger"},
	"rejected":            {"已拒绝", "参数或有效期无效", "danger"},
	"unknown":             {"状态未知", "请人工核对节点状态", "partial"},
	"pending":             {"排队中", "", "waiting"},
	"sent":                {"已下发", "等待结果", "waiting"},
	"retired":             {"已失效", "节点世代已变更", ""},
	"digest_mismatch":     {"失败", "软件包摘要不符，请核对来源", "danger"},
	"download_failed":     {"失败", "请检查软件下载和磁盘空间", "danger"},
	"dependency_failed":   {"失败", "请检查包锁、软件源和依赖", "danger"},
	"existing_install":    {"已阻止", "请核对已有安装和配置残留", "danger"},
	"invalid_config":      {"已阻止", "请检查首启参数", "danger"},
	"template_mismatch":   {"已阻止", "主配置与原厂模板不符，请手动配置", "danger"},
	"certificate_invalid": {"已阻止", "请核对证书链、域名、有效期、私钥配对和权限", "danger"},
	"passwd_invalid":      {"已阻止", "请用 ocpasswd 创建可用账号并核对 passwd 权限", "danger"},
	"hook_invalid":        {"已阻止", "断线 Hook 内容或权限不符", "danger"},
	"forwarding_disabled": {"已阻止", "请在节点启用 IPv4 转发", "danger"},
	"port_unavailable":    {"已阻止", "TCP 或 UDP 端口不可用，请检查 Caddy 等监听服务", "danger"},
	"route_unavailable":   {"已阻止", "无法确认目标路由，请核对出口与 iproute 工具", "danger"},
	"pool_conflict":       {"已阻止", "地址池与本机网段或目标路由重叠", "danger"},
	"test_config_failed":  {"已阻止", "候选配置未通过 ocserv --test-config", "danger"},
	"unit_changed":        {"已阻止", "请核对软件包、默认服务单元、配置与运行状态", "danger"},
	"preview_changed":     {"已阻止", "预览已失效或节点环境变化，请重新预检", "danger"},
	"enable_failed":       {"自启失败", "未确认开机自启，请在节点核对服务", "danger"},
	"start_restored":      {"启动失败", "服务已停，已恢复原配置，请检查节点日志", "danger"},
	"start_unverified":    {"启动待核实", "已保留现场，请核对监听端口、服务和 occtl", "partial"},
}

func (p *page) operations(db *sql.DB, query url.Values) error {
	offset := 0
	if query.Has("offset") {
		var err error
		offset, err = strconv.Atoi(query.Get("offset"))
		if err != nil || offset < 0 || offset > 1<<31 {
			return badInput
		}
	}
	rows, err := db.Query(`SELECT c.id,c.node_id,n.name,c.created_at,c.action,coalesce(c.result,CASE
 WHEN c.sent AND e.state='current' AND coalesce(json_extract(c.action,'$.Upgrade'),json_extract(c.action,'$.InstallOcserv'),json_extract(c.action,'$.Configure'),json_extract(c.action,'$.Tuner')) IS NOT NULL AND c.created_at+900>unixepoch() THEN 'sent'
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
		if err = json.Unmarshal([]byte(data), &v); err != nil {
			return err
		}
		v.commandOutcome = outcomes[code]
		if v.Tuner != nil && code == "failed" {
			v.Detail = "请检查 Tuner 安装日志"
		}
		if v.InstallOcserv != "" {
			switch code {
			case "sent":
				v.Detail = "等待节点确认"
				for _, node := range p.Nodes {
					if node.ID == v.NodeID && node.Ocserv != nil && node.Ocserv.RunningID == v.ID {
						v.Status, v.Detail = "安装中", "等待安装回执"
					}
				}
			case "failed":
				v.Detail = "请检查节点首装日志"
			case "success":
				v.Detail = "软件包已核实"
			}
		}
		if v.Upgrade != "" {
			switch code {
			case "sent":
				v.Status, v.Detail = "升级中", "等待目标版本心跳"
			case "failed":
				v.Detail = "请检查节点升级日志"
			}
		}
		p.Commands = append(p.Commands, v)
	}
	return rows.Err()
}
