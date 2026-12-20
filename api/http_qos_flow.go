package api

import (
	"time"

	"sealchat/utils"
)

const (
	qosTick       = 250 * time.Millisecond
	qosActive     = 1500 * time.Millisecond
	qosSmallReply = 32 << 10
	qosBulk       = 256 << 10
)

// The controller only runs while chat is active. All state except the two
// hot-path counters is protected by flowMu.
type qosFlow struct {
	lastTick, lastChat, lastSample time.Time
	peers                          [8]*qosPeer
	phase                          int
	congested                      bool
	drainUntil                     time.Time
	load                           [4]float64
	cursor                         int
	queue                          *qosQueue
}

// Keep a short memory of sustained bulk writes even before chat starts.
// Sample once per chunk group, not once per socket write.
func (l *httpLease) recordBulk(n int) {
	l.windowBytes += n
	if l.windowBytes < 16<<10 {
		return
	}
	now := time.Now()
	elapsed := now.Sub(l.window)
	if elapsed < 100*time.Millisecond {
		return
	}
	cfg := l.q.cfg.Load()
	if cfg.Enabled && l.sent >= qosBulk && float64(l.windowBytes) >= float64(cfg.BandwidthMbps)*125000*0.2*elapsed.Seconds() {
		l.q.bulkUntil.Store(now.Add(500 * time.Millisecond).UnixNano())
	}
	l.window, l.windowBytes = now, 0
}

func (q *httpQoS) chat(p *qosPeer, now time.Time) {
	cfg := q.cfg.Load()
	if !cfg.Enabled || p == nil {
		return
	}
	q.flowMu.Lock()
	defer q.flowMu.Unlock()
	if cfg != q.cfg.Load() {
		return
	}
	f := &q.flow
	if f.lastTick.IsZero() {
		q.bytes.Store(0)
		f.lastTick = now
		q.chatting.Store(true)
		if q.bulkUntil.Load() > now.UnixNano() {
			// Drain an existing bulk backlog before waiting for the first RTT.
			f.lastSample, f.drainUntil = now, now.Add(2*qosTick)
			q.setRate(int64(cfg.BandwidthMbps) * 125000 / 10)
		}
		time.AfterFunc(qosTick, func() { q.tick(cfg) })
	}
	f.lastChat = now
	slot := -1
	for i, peer := range f.peers {
		if peer != nil && peer.user == p.user {
			if peer == p {
				p.active = now
			}
			return
		}
		if slot < 0 && (peer == nil || now.Sub(peer.active) >= qosActive) {
			slot = i
		}
	}
	if slot >= 0 {
		p.active, p.delay, p.fresh = now, 0, false
		f.peers[slot] = p
	}
}

func (q *httpQoS) tick(cfg *utils.QoSConfig) {
	q.flowMu.Lock()
	defer q.flowMu.Unlock()
	if cfg != q.cfg.Load() {
		return
	}
	now := time.Now()
	f := &q.flow
	if now.Sub(f.lastChat) >= qosActive {
		q.chatting.Store(false)
		q.setRate(0)
		q.flow = qosFlow{}
		return
	}
	demand := float64(q.bytes.Swap(0)) / now.Sub(f.lastTick).Seconds()
	f.lastTick = now
	q.adjust(now, demand, cfg)
	time.AfterFunc(qosTick, func() { q.tick(cfg) })
}

func (q *httpQoS) adjust(now time.Time, demand float64, cfg *utils.QoSConfig) {
	f := &q.flow
	capacity := int64(cfg.BandwidthMbps) * 125000
	budget := q.rate.Load()
	if budget == 0 {
		budget = capacity
	}
	// TCP may accept a burst and then block across several control ticks.
	// Keep a second of load so delayed pongs survive a quiet write interval.
	f.load[f.cursor] = demand
	f.cursor = (f.cursor + 1) % len(f.load)
	var average float64
	for _, v := range f.load {
		average += v / float64(len(f.load))
	}
	demand = max(average, demand)
	busy := demand >= float64(budget)*0.25
	f.phase ^= 1
	var users, samples, slow, severe, healthy int
	for i, p := range f.peers {
		if p == nil || now.Sub(p.active) >= qosActive {
			f.peers[i] = nil
			continue
		}
		users++
		if busy && i%2 == f.phase {
			p.requestProbe()
		}
		if f.phase != 0 || !p.fresh {
			continue
		}
		samples++
		if p.delay >= 50*time.Millisecond {
			slow++
		}
		if p.delay >= 100*time.Millisecond {
			severe++
		}
		if p.delay <= 20*time.Millisecond {
			healthy++
		}
		p.fresh, p.delay = false, 0
	}
	// No feedback is not evidence of congestion. Never keep an old cap
	// indefinitely if pongs stop arriving or a download finishes.
	if now.Sub(f.lastSample) > 1250*time.Millisecond {
		f.congested = false
		q.setRate(0)
		budget = capacity
	}
	if !f.drainUntil.IsZero() {
		if !now.Before(f.drainUntil) {
			f.drainUntil = time.Time{}
			q.setRate(capacity * 7 / 10)
		}
		return
	}
	if f.phase != 0 || !busy || samples == 0 {
		return
	}
	f.lastSample = now
	required := min(2, users)
	bad := slow >= required && slow*2 >= samples
	if users == 1 && demand < float64(budget)*0.7 {
		bad = false
	}
	switch {
	case bad && f.congested:
		factor := cfg.HTTPRatio
		if severe >= required {
			factor = cfg.AssetRatio
		}
		q.setRate(max(capacity/10, int64(float64(budget)*factor)))
	case healthy*2 > samples && budget < capacity:
		q.setRate(min(budget+capacity/20, capacity*85/100))
	}
	f.congested = bad
}

type qosGrant struct {
	size  int
	ready chan int
}

// Weighted byte round robin. Only waiting writers occupy slots. No reserved
// bandwidth or accumulated credit when either class is empty.
type qosQueue struct {
	waiting [2][]qosGrant
	served  [2]int
	next    time.Time
	timer   *time.Timer
}

func (q *httpQoS) setRate(rate int64) {
	q.rate.Store(rate)
	if rate != 0 {
		if q.flow.queue == nil {
			q.flow.queue = &qosQueue{}
		}
		return
	}
	q.flow.drainUntil = time.Time{}
	if s := q.flow.queue; s != nil {
		q.flow.queue = nil
		if s.timer != nil {
			s.timer.Stop()
		}
		for _, list := range s.waiting {
			for _, g := range list {
				g.ready <- g.size
			}
		}
	}
}

func (s *qosQueue) take(quantum int) (qosGrant, int) {
	class := 0
	if len(s.waiting[0]) == 0 || len(s.waiting[1]) > 0 && s.served[0] > 4*s.served[1] {
		class = 1
	}
	if len(s.waiting[0]) == 0 || len(s.waiting[1]) == 0 {
		s.served = [2]int{}
	}
	g := s.waiting[class][0]
	s.waiting[class][0] = qosGrant{}
	s.waiting[class] = s.waiting[class][1:]
	n := min(quantum, g.size)
	s.served[class] += n
	round := min(s.served[0]/4, s.served[1])
	s.served[0] -= 4 * round
	s.served[1] -= round
	return g, n
}

func (q *httpQoS) schedule(s *qosQueue) {
	rate := q.rate.Load()
	now := time.Now()
	for len(s.waiting[0])+len(s.waiting[1]) > 0 {
		if delay := s.next.Sub(now); delay > 0 {
			s.timer = time.AfterFunc(delay, func() {
				q.flowMu.Lock()
				defer q.flowMu.Unlock()
				if s == q.flow.queue {
					s.timer = nil
					q.schedule(s)
				}
			})
			return
		}
		if s.next.Before(now.Add(-time.Millisecond)) {
			s.next = now.Add(-time.Millisecond)
		}
		g, n := s.take(min(16384, max(128, int(rate/100))))
		s.next = s.next.Add(time.Duration(int64(n) * int64(time.Second) / rate))
		g.ready <- n
	}
}

func (q *httpQoS) nextChunk(l *httpLease, size int) int {
	size = min(size, 64<<10)
	if q.rate.Load() == 0 {
		if !q.chatting.Load() || q.bytes.Load() < int64(q.cfg.Load().BandwidthMbps)*25000 {
			return min(size, max(4096, q.cfg.Load().BandwidthMbps*1250))
		}
		q.flowMu.Lock()
		if q.chatting.Load() && q.rate.Load() == 0 {
			q.flow.lastSample = time.Now()
			q.setRate(int64(q.cfg.Load().BandwidthMbps) * 125000 * 85 / 100)
		}
		q.flowMu.Unlock()
	}
	if l.class != asset && l.sent < qosSmallReply {
		return min(size, qosSmallReply-int(l.sent))
	}
	class := 0
	if l.sent >= qosBulk {
		class = 1
	}
	q.flowMu.Lock()
	s := q.flow.queue
	if s == nil {
		q.flowMu.Unlock()
		return size
	}
	g := qosGrant{size, make(chan int, 1)}
	s.waiting[class] = append(s.waiting[class], g)
	if s.timer == nil {
		q.schedule(s)
	}
	q.flowMu.Unlock()
	return <-g.ready
}
