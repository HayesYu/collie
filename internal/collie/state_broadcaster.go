package collie

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

func jsonContentETag(b []byte) string {
	sum := sha256.Sum256(b)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

type herdrSnapshot struct {
	ws       []Workspace
	wsErr    error
	panes    []Pane
	panesErr error
	agents   []Agent
	answered map[string]bool
	agentsOK bool
}

// fetchHerdrSnapshot queries workspaces, panes, and agents concurrently so
// cross-machine RPC round-trips overlap in a single RTT instead of stacking 3x.
func (s *Server) fetchHerdrSnapshot(ctx context.Context) herdrSnapshot {
	if s == nil || s.herdr == nil {
		err := errors.New("herdr unavailable")
		return herdrSnapshot{wsErr: err, panesErr: err}
	}
	var snap herdrSnapshot
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		snap.ws, snap.wsErr = s.herdr.Workspaces(ctx)
	}()
	go func() {
		defer wg.Done()
		snap.panes, snap.panesErr = s.herdr.Panes(ctx)
	}()
	go func() {
		defer wg.Done()
		agents, answered, err := s.herdr.AgentsWithStatus(ctx)
		if err == nil {
			snap.agents = agents
			snap.answered = answered
			snap.agentsOK = true
		}
	}()
	wg.Wait()
	return snap
}

type stateSnapshot struct {
	seq       uint64
	hasSuper  bool
	superJSON []byte
	superETag string
	hasState  bool
	stateJSON []byte
	stateETag string
	hasQuota  bool
	quotaJSON []byte
}

// stateBroadcaster fans out one shared periodic/event-driven snapshot across
// all active /api/events and /api/super/events SSE clients. It starts lazily
// on the first subscriber and stops automatically when the last client leaves.
type stateBroadcaster struct {
	mu           sync.Mutex
	gen          uint64
	snap         stateSnapshot
	subs         map[chan struct{}]struct{}
	running      bool
	stopCancel   context.CancelFunc
	pollInterval time.Duration
}

func (s *Server) broadcaster() *stateBroadcaster {
	s.bcastMu.Lock()
	defer s.bcastMu.Unlock()
	if s.bcast == nil {
		s.bcast = &stateBroadcaster{
			subs:         map[chan struct{}]struct{}{},
			pollInterval: 1 * time.Second,
		}
	}
	return s.bcast
}

func (b *stateBroadcaster) subscribe(s *Server) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	if b.subs == nil {
		b.subs = map[chan struct{}]struct{}{}
	}
	b.subs[ch] = struct{}{}
	if !b.running {
		ctx, cancel := context.WithCancel(context.Background())
		b.gen++
		runGen := b.gen
		b.stopCancel = cancel
		b.running = true
		b.snap = stateSnapshot{}
		interval := b.pollInterval
		if interval <= 0 {
			interval = 1 * time.Second
		}
		go b.run(ctx, s, runGen, interval)
	} else if b.snap.seq > 0 {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	b.mu.Unlock()

	unsub := func() {
		b.mu.Lock()
		delete(b.subs, ch)
		if len(b.subs) == 0 && b.running {
			cancel := b.stopCancel
			b.stopCancel = nil
			b.running = false
			b.gen++
			b.snap = stateSnapshot{}
			b.mu.Unlock()
			if cancel != nil {
				cancel()
			}
			return
		}
		b.mu.Unlock()
	}
	return ch, unsub
}

func (b *stateBroadcaster) snapshot() stateSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snap
}

func (b *stateBroadcaster) run(ctx context.Context, s *Server, runGen uint64, interval time.Duration) {
	var supCh <-chan struct{}
	if s.sup != nil {
		c, done := s.sup.subscribe()
		defer done()
		supCh = c
	}
	var quotaCh <-chan struct{}
	if qm := s.quotaMgr(); qm != nil {
		c, done := qm.subscribe()
		defer done()
		quotaCh = c
	}
	tick := time.NewTicker(interval)
	defer tick.Stop()

	for {
		b.refresh(ctx, s, runGen)
		select {
		case <-ctx.Done():
			return
		case <-supCh:
		case <-quotaCh:
		case <-tick.C:
		}
	}
}

func (b *stateBroadcaster) refresh(ctx context.Context, s *Server, runGen uint64) {
	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var hsnap herdrSnapshot
	if s.herdr != nil {
		hsnap = s.fetchHerdrSnapshot(qctx)
	}

	var (
		hasSuper  bool
		superJSON []byte
		hasQuota  bool
		quotaJSON []byte
		hasState  bool
		stateJSON []byte
	)
	if s.sup != nil {
		var live map[string]liveAgent
		if hsnap.agentsOK {
			live, _, _ = s.sup.liveAgentsFromList(qctx, hsnap.agents)
		}
		superJSON, _ = json.Marshal(s.superStateWithLive(live))
		hasSuper = true
	}
	if qm := s.quotaMgr(); qm != nil {
		if snap, ok := qm.CachedSnapshot(); ok {
			quotaJSON, _ = json.Marshal(snap)
			hasQuota = true
		}
	}
	if s.herdr != nil {
		stateJSON, _ = json.Marshal(s.stateFromSnapshot(qctx, hsnap))
		hasState = true
	}

	b.mu.Lock()
	if !b.running || b.gen != runGen {
		b.mu.Unlock()
		return
	}
	changed := b.snap.seq == 0
	if hasSuper && (!b.snap.hasSuper || !bytes.Equal(b.snap.superJSON, superJSON)) {
		b.snap.hasSuper = true
		b.snap.superJSON = superJSON
		b.snap.superETag = jsonContentETag(superJSON)
		changed = true
	}
	if hasQuota && (!b.snap.hasQuota || !bytes.Equal(b.snap.quotaJSON, quotaJSON)) {
		b.snap.hasQuota = true
		b.snap.quotaJSON = quotaJSON
		changed = true
	}
	if hasState && (!b.snap.hasState || !bytes.Equal(b.snap.stateJSON, stateJSON)) {
		b.snap.hasState = true
		b.snap.stateJSON = stateJSON
		b.snap.stateETag = jsonContentETag(stateJSON)
		changed = true
	}
	if changed {
		b.snap.seq++
		for ch := range b.subs {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
	}
	b.mu.Unlock()
}
