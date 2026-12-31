package server

import (
	"time"

	"github.com/GentleKingson/ocserv-pilot/protocol"
)

const (
	rateInterval = 10 * time.Second
	rateWindow   = 10 * time.Minute
)

type ratePoint struct {
	At       int64
	Up, Down float64
	Partial  bool `json:",omitempty"`
}

type rateSample struct {
	received       time.Time
	up, down       float64
	valid, partial bool
}

// 两次心跳可能因网络抖动落在同一轮。只保留最近两次汇总，不保留连接明细。
type rateQueue struct {
	older, newer rateSample
	started      bool
}

func sumRates(users []protocol.OnlineUser) (up, down float64, valid int) {
	for _, u := range users {
		if u.RateValid {
			up += u.UpRate
			down += u.DownRate
			valid++
		}
	}
	return
}

func (n *Nodes) sampleRates(now time.Time) error {
	point := n.takeRatePoint(now)
	tx, err := n.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 缺测时也清理旧点，但不把缺测写成零速率。
	if _, err = tx.Exec(`DELETE FROM rate_samples WHERE sampled_at<=? OR sampled_at>?`, now.Add(-rateWindow).Unix(), now.Unix()); err != nil {
		return err
	}
	if point.At != 0 {
		if _, err = tx.Exec(`INSERT OR REPLACE INTO rate_samples(sampled_at,up_rate,down_rate,partial) VALUES(?,?,?,?)`, point.At, point.Up, point.Down, point.Partial); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (n *Nodes) takeRatePoint(now time.Time) ratePoint {
	n.mu.Lock()
	defer n.mu.Unlock()
	var point ratePoint
	for id, q := range n.pendingRates {
		// 初次对齐时留半个周期余量，避免心跳在采样时刻前后摆动造成断线。
		var sample rateSample
		if now.Sub(q.older.received) < rateInterval*3/2 {
			sample = q.older
		} else if age := now.Sub(q.newer.received); age < rateInterval*3/2 && (q.started || age >= rateInterval/2) {
			sample = q.newer
			q.newer = rateSample{}
		}
		q.older = rateSample{}
		q.started = !sample.received.IsZero()
		n.pendingRates[id] = q
		if !sample.valid {
			point.Partial = true
			continue
		}
		point.At = now.Unix()
		point.Up += sample.up
		point.Down += sample.down
		point.Partial = point.Partial || sample.partial
	}
	return point
}

func (n *Nodes) recentRates(now time.Time) ([]ratePoint, error) {
	rows, err := n.read.Query(`SELECT sampled_at,up_rate,down_rate,partial FROM rate_samples
		WHERE sampled_at>? AND sampled_at<=? ORDER BY sampled_at`, now.Add(-rateWindow).Unix(), now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var points []ratePoint
	for rows.Next() {
		var p ratePoint
		if err := rows.Scan(&p.At, &p.Up, &p.Down, &p.Partial); err != nil {
			return nil, err
		}
		points = append(points, p)
	}
	return points, rows.Err()
}
