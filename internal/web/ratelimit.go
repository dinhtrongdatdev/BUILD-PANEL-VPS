package web

import (
	"context"
	"sync"
	"time"

	"vpanel/internal/rpc"
)

// limiter is a per-key token bucket. Keys are client addresses.
type limiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*bucket
	maxKeys int
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newLimiter(perSecond, burst float64) *limiter {
	return &limiter{rate: perSecond, burst: burst, buckets: map[string]*bucket{}, maxKeys: 20000}
}

// allow reports whether key may proceed, consuming one token if so.
func (l *limiter) allow(key string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= l.maxKeys {
			// Under a flood from many addresses, fail closed for new ones
			// rather than grow without bound.
			return false
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens += now.Sub(b.last).Seconds() * l.rate
	if b.tokens > l.burst {
		b.tokens = l.burst
	}
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

// sweep drops buckets that have been idle long enough to be full again.
func (l *limiter) sweep(now time.Time) {
	idle := time.Duration(l.burst/l.rate*float64(time.Second)) + time.Minute
	l.mu.Lock()
	defer l.mu.Unlock()
	for k, b := range l.buckets {
		if now.Sub(b.last) > idle {
			delete(l.buckets, k)
		}
	}
}

// probeReporter batches "someone hit the port without the entrance" events
// and hands them to the core, which decides about bans. Batching keeps a
// scan from turning into one RPC per request.
type probeReporter struct {
	mu     sync.Mutex
	counts map[string]*probe
	core   *rpc.Client
}

type probe struct {
	kind   string
	count  int
	detail string
}

const maxProbeKeys = 5000

func newProbeReporter(core *rpc.Client) *probeReporter {
	return &probeReporter{counts: map[string]*probe{}, core: core}
}

func (p *probeReporter) add(ip, kind, detail string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := kind + "|" + ip
	e, ok := p.counts[key]
	if !ok {
		if len(p.counts) >= maxProbeKeys {
			return
		}
		e = &probe{kind: kind}
		p.counts[key] = e
	}
	e.count++
	e.detail = detail
}

func (p *probeReporter) flush(ctx context.Context) {
	p.mu.Lock()
	batch := p.counts
	p.counts = map[string]*probe{}
	p.mu.Unlock()
	for key, e := range batch {
		ip := key[len(e.kind)+1:]
		cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, _ = rpc.Invoke[rpc.GuardReport, rpc.Empty](cctx, p.core, rpc.MGuardReport, rpc.Meta{ClientIP: ip},
			&rpc.GuardReport{IP: ip, Kind: e.kind, Detail: e.detail, Count: e.count})
		cancel()
	}
}

func (p *probeReporter) run(ctx context.Context, limiters ...*limiter) {
	flush := time.NewTicker(10 * time.Second)
	sweep := time.NewTicker(time.Minute)
	defer flush.Stop()
	defer sweep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-flush.C:
			p.flush(ctx)
		case now := <-sweep.C:
			for _, l := range limiters {
				l.sweep(now)
			}
		}
	}
}
