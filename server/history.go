package server

import (
	"cmp"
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

type bucket struct {
	volume
	Start, End int64
}

func (v volume) Total() int64 { return v.Up + v.Down }

type auditView struct {
	NodeID      int64
	Name, Epoch string
	protocol.Audit
}

func (p *page) overview(db *sql.DB) error {
	loc := p.location()
	now := p.Now.In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).Unix()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc).Unix()
	end := now.Truncate(time.Hour).Add(time.Hour)
	trafficURL := func(midnight int64, group string) string {
		// 非整点时区只计入当地午夜之后开始的 UTC 小时桶。
		start := time.Unix(midnight, 0).In(loc).Add(time.Hour - time.Second).Truncate(time.Hour)
		to := end
		if start.Equal(to) {
			to = start.Add(time.Hour)
		}
		const layout = "2006-01-02T15:04"
		q := url.Values{"from": {start.Format(layout)}, "to": {to.Format(layout)}, "group": {group},
			"fromUTC": {start.UTC().Format(layout)}, "toUTC": {to.UTC().Format(layout)}}
		if p.KeepTZ() {
			q.Set("tz", p.TZName())
		}
		return "/traffic?" + q.Encode()
	}
	p.TodayURL, p.MonthURL = trafficURL(today, "hour"), trafficURL(month, "day")
	rows, err := db.Query(`SELECT hour_start>=?,sum(upload_bytes),sum(download_bytes) FROM traffic_hourly WHERE hour_start>=? AND hour_start<? GROUP BY 1`, today, month, end.Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var isToday bool
		var v volume
		if err = rows.Scan(&isToday, &v.Up, &v.Down); err != nil {
			return err
		}
		if p.Month == nil {
			p.Month = &volume{}
		}
		p.Month.Up += v.Up
		p.Month.Down += v.Down
		if isToday {
			p.Today = &v
		}
	}
	return rows.Err()
}

func (p *page) history(db *sql.DB, q url.Values) error {
	if tz := q.Get("tz"); tz != "" {
		if loc, ok := loadLocation(tz); ok {
			p.Loc = loc
			p.ExplicitTZ = true
		}
	}
	loc := p.location()
	p.User = q.Get("user")
	const layout = "2006-01-02T15:04"
	to := p.Now.Truncate(time.Hour).Add(time.Hour).In(loc)
	from := to.Add(-24 * time.Hour)
	if p.Path == "/audits" {
		from = p.Now.Add(-30 * 24 * time.Hour).Truncate(time.Hour).In(loc)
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
	parseBound := func(key, value string, fallback time.Time) (time.Time, error) {
		if !q.Has(key) {
			return fallback, nil
		}
		// 回拨时同一当地时间对应两个时刻。手动改过时间后，旧的 UTC 值不再适用。
		if p.Path == "/traffic" && q.Has(key+"UTC") {
			exact, err := time.Parse(layout, q.Get(key+"UTC"))
			if err != nil {
				return time.Time{}, err
			}
			if exact.In(loc).Format(layout) == value {
				return exact.In(loc), nil
			}
		}
		return time.ParseInLocation(layout, value, loc)
	}
	from, startErr := parseBound("from", p.From, from)
	to, endErr := parseBound("to", p.To, to)
	if startErr != nil || endErr != nil || !from.Before(to) {
		p.Error = "请输入有效的时间范围，起始时间须早于结束时间。"
		return badInput
	}
	if p.Path != "/audits" {
		from = from.UTC().Truncate(time.Hour).In(loc)
		if !to.UTC().Equal(to.UTC().Truncate(time.Hour)) {
			to = to.UTC().Truncate(time.Hour).Add(time.Hour).In(loc)
		}
		p.FromUTC, p.ToUTC = from.UTC().Format(layout), to.UTC().Format(layout)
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
		if p.KeepTZ() {
			q.Set("tz", p.TZName())
		}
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
	switch p.Group {
	case "hour":
		p.ChartStart = from.Unix()
		p.ChartLast = max(from.Unix(), to.Unix()-3600)
	case "day":
		p.ChartStart = time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, loc).Unix()
		last := to.Add(-time.Second).In(loc)
		p.ChartLast = time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, loc).Unix()
	case "month":
		p.ChartStart = time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, loc).Unix()
		last := to.Add(-time.Second).In(loc)
		p.ChartLast = time.Date(last.Year(), last.Month(), 1, 0, 0, 0, 0, loc).Unix()
	default:
		return badInput
	}
	const source = `,sum(upload_bytes),sum(download_bytes) FROM traffic_hourly WHERE hour_start>=? AND hour_start<?` + filter + `GROUP BY 1 `
	rows, err := db.Query(`SELECT hour_start`+source+`ORDER BY 1 DESC`, args...)
	if err != nil {
		return err
	}
	p.Periods, err = aggregatePeriods(rows, p.Group, loc)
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

func aggregatePeriods(rows *sql.Rows, group string, loc *time.Location) ([]bucket, error) {
	defer rows.Close()
	var out []bucket
	if group == "hour" {
		seen := map[string]int{}
		for rows.Next() {
			var at, up, down int64
			if err := rows.Scan(&at, &up, &down); err != nil {
				return nil, err
			}
			label := time.Unix(at, 0).In(loc).Format("2006-01-02 15:04")
			seen[label]++
			out = append(out, bucket{volume: volume{Label: label, Up: up, Down: down}, Start: at, End: at + 3600})
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for i := range out {
			if seen[out[i].Label] > 1 {
				out[i].Label += " " + tzOffset(time.Unix(out[i].Start, 0).In(loc))
			}
		}
		return out, nil
	}
	index := map[string]int{}
	for rows.Next() {
		var at, up, down int64
		if err := rows.Scan(&at, &up, &down); err != nil {
			return nil, err
		}
		t := time.Unix(at, 0).In(loc)
		var key string
		var start, end time.Time
		if group == "day" {
			key = t.Format("2006-01-02")
			start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
			end = start.AddDate(0, 0, 1)
		} else {
			key = t.Format("2006-01")
			start = time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, loc)
			end = start.AddDate(0, 1, 0)
		}
		if i, ok := index[key]; ok {
			out[i].Up += up
			out[i].Down += down
		} else {
			index[key] = len(out)
			out = append(out, bucket{volume: volume{Label: key, Up: up, Down: down}, Start: start.Unix(), End: end.Unix()})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b bucket) int { return cmp.Compare(b.Start, a.Start) })
	return out, nil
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
