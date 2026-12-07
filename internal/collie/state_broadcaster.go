package collie

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

const superResyncInterval = 30 * time.Second

type broadcastRefreshKind int

const (
	refreshFull broadcastRefreshKind = iota
	refreshTick
	refreshSuper
	refreshQuota
)

type superLiveDigest struct {
	routerAlive   bool
	routerPane    string
	routerStatus  string
	routerKind    string
	routerSession string
}

func computeSuperLiveDigest(live map[string]liveAgent) superLiveDigest {
	lr, ok := live[routerName]
	if !ok {
		return superLiveDigest{}
	}
	return superLiveDigest{
		routerAlive:   true,
		routerPane:    lr.Pane,
		routerStatus:  lr.Status,
		routerKind:    lr.Kind,
		routerSession: lr.Session,
	}
}

func superViewHasEphemeralTTL(v *superView) bool {
	if v == nil {
		return false
	}
	if v.Router.SilentAck != nil || v.UpdateError != nil {
		return true
	}
	for _, w := range v.Workers {
		if w != nil && w.AskSilenced {
			return true
		}
	}
	return false
}

type broadcasterRunState struct {
	lastHerdrSnap    herdrSnapshot
	hasHerdrSnap     bool
	lastLive         map[string]liveAgent
	lastSuperBuilt   bool
	lastSuperGen     uint64
	lastSuperLive    superLiveDigest
	lastTasksSig     string
	lastSuperHasTTL  bool
	lastSuperBuildAt time.Time
}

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

	herdrFetches atomic.Uint64
	superBuilds  atomic.Uint64
	superSkips   atomic.Uint64
	stateBuilds  atomic.Uint64
	quotaBuilds  atomic.Uint64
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

	var rs broadcasterRunState
	b.refresh(ctx, s, runGen, refreshFull, &rs)
	for {
		select {
		case <-ctx.Done():
			return
		case <-supCh:
			b.refresh(ctx, s, runGen, refreshSuper, &rs)
		case <-quotaCh:
			b.refresh(ctx, s, runGen, refreshQuota, &rs)
		case <-tick.C:
			b.refresh(ctx, s, runGen, refreshTick, &rs)
		}
	}
}

func (b *stateBroadcaster) refresh(ctx context.Context, s *Server, runGen uint64, kind broadcastRefreshKind, rs *broadcasterRunState) {
	if kind == refreshQuota {
		var hasQuota bool
		var quotaJSON []byte
		if qm := s.quotaMgr(); qm != nil {
			if snap, ok := qm.CachedSnapshot(); ok {
				s.attachRecentWorkerUsage(&snap, qm.nowTime())
				quotaJSON, _ = json.Marshal(snap)
				hasQuota = true
				b.quotaBuilds.Add(1)
			}
		}
		b.commitSnapshot(runGen, false, nil, hasQuota, quotaJSON, false, nil)
		return
	}

	qctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var (
		hsnap     herdrSnapshot
		haveHerdr bool
		prune     bool
	)
	switch kind {
	case refreshFull, refreshTick:
		if s.herdr != nil {
			hsnap = s.fetchHerdrSnapshot(qctx)
			b.herdrFetches.Add(1)
			rs.lastHerdrSnap = hsnap
			rs.hasHerdrSnap = true
			haveHerdr = true
			prune = true
		}
		if s.sup != nil {
			if haveHerdr && hsnap.agentsOK {
				rs.lastLive, _, _ = s.sup.liveAgentsFromList(qctx, hsnap.agents)
			} else {
				rs.lastLive = nil
			}
		}
	case refreshSuper:
		if s.herdr != nil && rs.hasHerdrSnap {
			hsnap = rs.lastHerdrSnap
			haveHerdr = true
			prune = false
		}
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
		curGen := s.sup.sseGeneration()
		curDigest := computeSuperLiveDigest(rs.lastLive)
		curTasksSig := memoryTasksDirSig(s.sup.memDir())
		now := s.sup.now()
		rebuildSuper := kind != refreshTick || !rs.lastSuperBuilt || rs.lastSuperHasTTL ||
			curGen != rs.lastSuperGen || curDigest != rs.lastSuperLive || curTasksSig != rs.lastTasksSig ||
			now.Sub(rs.lastSuperBuildAt) >= superResyncInterval || now.Before(rs.lastSuperBuildAt)
		if rebuildSuper {
			sv := s.superStateWithLive(rs.lastLive)
			superJSON, _ = json.Marshal(sv)
			hasSuper = true
			rs.lastSuperBuilt = true
			rs.lastSuperGen = curGen
			rs.lastSuperLive = curDigest
			rs.lastTasksSig = sv.TasksSig
			rs.lastSuperHasTTL = superViewHasEphemeralTTL(&sv)
			rs.lastSuperBuildAt = now
			b.superBuilds.Add(1)
		} else {
			b.superSkips.Add(1)
		}
	}
	if kind == refreshFull {
		if qm := s.quotaMgr(); qm != nil {
			if snap, ok := qm.CachedSnapshot(); ok {
				s.attachRecentWorkerUsage(&snap, qm.nowTime())
				quotaJSON, _ = json.Marshal(snap)
				hasQuota = true
				b.quotaBuilds.Add(1)
			}
		}
	}
	if s.herdr != nil && haveHerdr {
		stateJSON, _ = json.Marshal(s.stateFromSnapshotWithPrune(qctx, hsnap, prune))
		hasState = true
		b.stateBuilds.Add(1)
	}

	b.commitSnapshot(runGen, hasSuper, superJSON, hasQuota, quotaJSON, hasState, stateJSON)
}

func (b *stateBroadcaster) commitSnapshot(runGen uint64, hasSuper bool, superJSON []byte, hasQuota bool, quotaJSON []byte, hasState bool, stateJSON []byte) {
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
