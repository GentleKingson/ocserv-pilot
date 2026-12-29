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

func (n *Nodes) sampleRates(now time.Time) {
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
	n.rates[n.rateIndex] = point
	n.rateIndex = (n.rateIndex + 1) % len(n.rates)
}

func (n *Nodes) recentRates(now time.Time) []ratePoint {
	n.mu.RLock()
	defer n.mu.RUnlock()
	points := make([]ratePoint, 0, len(n.rates))
	cutoff := now.Add(-rateWindow).Unix()
	for i := range n.rates {
		p := n.rates[(n.rateIndex+i)%len(n.rates)]
		if p.At != 0 && p.At > cutoff && p.At <= now.Unix() {
			points = append(points, p)
		}
	}
	return points
}
