package server

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

type volume struct {
	Label    string
	Up, Down int64
}

func (v volume) Total() int64 { return v.Up + v.Down }

type auditView struct {
	NodeID      int64
	Name, Epoch string
	protocol.Audit
}

func (p *page) overview(db *sql.DB) error {
	today := p.Now.Truncate(24 * time.Hour)
	month := today.AddDate(0, 0, 1-today.Day()).Unix()
	start := p.Now.Truncate(time.Hour).Unix() - 23*3600
	rows, err := db.Query(`SELECT hour_start,sum(upload_bytes),sum(download_bytes) FROM traffic_hourly WHERE hour_start>=? AND hour_start<? GROUP BY hour_start`, min(month, start), start+24*3600)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var v volume
		if err = rows.Scan(&at, &v.Up, &v.Down); err != nil {
			return err
		}
		if at >= start {
			p.Trend[(at-start)/3600] = &v
		}
		if at >= month {
			if p.Month == nil {
				p.Month = &volume{}
			}
			p.Month.Up += v.Up
			p.Month.Down += v.Down
		}
		if at >= today.Unix() {
			if p.Today == nil {
				p.Today = &volume{}
			}
			p.Today.Up += v.Up
			p.Today.Down += v.Down
		}
	}
	return rows.Err()
}

func (p *page) history(db *sql.DB, q url.Values) error {
	p.User = q.Get("user")
	const layout = "2006-01-02T15:04"
	to := p.Now.Truncate(time.Hour).Add(time.Hour)
	from := to.Add(-24 * time.Hour)
	if p.Path == "/audits" {
		from = p.Now.Add(-30 * 24 * time.Hour).Truncate(time.Hour)
	} else {
		p.Group = q.Get("group")
		if p.Group == "" {
			p.Group = "hour"
		}
	}
	p.From, p.To = from.Format(layout), to.Format(layout)
	if q.Has("from") {
		p.From = q.Get("from")
	}
	if q.Has("to") {
		p.To = q.Get("to")
	}
	if s := q.Get("node"); s != "" {
		id, err := strconv.ParseInt(s, 10, 64)
		if err != nil || id <= 0 || !slices.ContainsFunc(p.Nodes, func(n nodeView) bool { return n.ID == id }) {
			p.InvalidNode = s
			p.Error = "节点不存在，请重新选择节点。"
			return badInput
		}
		p.Node = id
	}
	from, startErr := time.Parse(layout, p.From)
	to, endErr := time.Parse(layout, p.To)
	if startErr != nil || endErr != nil || !from.Before(to) {
		p.Error = "请输入有效的时间范围，起始时间须早于结束时间。"
		return badInput
	}
	if p.Path != "/audits" {
		from = from.Truncate(time.Hour)
		if to != to.Truncate(time.Hour) {
			to = to.Truncate(time.Hour).Add(time.Hour)
		}
	}
	p.From, p.To = from.Format(layout), to.Format(layout)
	args := []any{from.Unix(), to.Unix(), p.Node, p.Node, p.User, p.User}
	const filter = ` AND (?=0 OR node_id=?) AND (?='' OR username=?) `
	if p.Path == "/audits" {
		args[0] = max(from.Unix(), p.Now.Unix()-retention)
		offset := 0
		if q.Has("offset") {
			var err error
			offset, err = strconv.Atoi(q.Get("offset"))
			if err != nil || offset < 0 || offset > 1<<31 {
				return badInput
			}
		}
		q.Set("from", p.From)
		q.Set("to", p.To)
		if offset > 0 {
			q.Set("offset", strconv.Itoa(max(0, offset-50)))
			p.Prev = "?" + q.Encode()
		}
		rows, err := db.Query(`SELECT node_id,name,epoch_id,detail FROM session_audits JOIN nodes ON nodes.id=node_id WHERE ended_at>=? AND ended_at<?`+filter+`ORDER BY ended_at DESC,session_audits.rowid DESC LIMIT 51 OFFSET ?`, append(args, offset)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if len(p.Audits) == 50 {
				q.Set("offset", strconv.Itoa(offset+50))
				p.Next = "?" + q.Encode()
				break
			}
			var a auditView
			var data []byte
			if err = rows.Scan(&a.NodeID, &a.Name, &a.Epoch, &data); err != nil {
				return err
			}
			if err = json.Unmarshal(data, &a.Audit); err != nil {
				return err
			}
			p.Audits = append(p.Audits, a)
		}
		return rows.Err()
	}
	format := map[string]string{"hour": "%Y-%m-%d %H:00", "day": "%Y-%m-%d", "month": "%Y-%m"}[p.Group]
	if format == "" {
		return badInput
	}
	const source = `,sum(upload_bytes),sum(download_bytes) FROM traffic_hourly WHERE hour_start>=? AND hour_start<?` + filter + `GROUP BY 1 `
	rows, err := db.Query(`SELECT strftime(?,hour_start,'unixepoch')`+source+`ORDER BY 1 DESC`, append([]any{format}, args...)...)
	if err != nil {
		return err
	}
	p.Periods, err = volumes(rows)
	if err != nil {
		return err
	}
	rows, err = db.Query(`SELECT username`+source+`ORDER BY sum(upload_bytes)+sum(download_bytes) DESC,username LIMIT 20`, args...)
	if err != nil {
		return err
	}
	p.Ranking, err = volumes(rows)
	return err
}

func volumes(rows *sql.Rows) ([]volume, error) {
	defer rows.Close()
	var out []volume
	for rows.Next() {
		var v volume
		if err := rows.Scan(&v.Label, &v.Up, &v.Down); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
