package smart

import (
	"math"
	"sync"
	"time"
)

const (
	stabilityNodeLimit      = 4096
	stabilityMinFactor      = 0.5
	stabilityTransitionDrop = 0.12
	stabilityFailureDrop    = 0.04
	stabilityHalfLife       = 6 * time.Hour
	stabilityEntryTTL       = 24 * time.Hour
)

type stabilityState struct {
	knownAlive bool
	hasAlive   bool
	penalty    float64
	updatedAt  time.Time
}

// StabilityWatch tracks per-node flapping and repeated failures using an
// exponentially decaying penalty within a 24h window. A node with no recorded
// issues always returns Factor == 1.0. Zero value is ready to use.
type StabilityWatch struct {
	mu    sync.RWMutex
	nodes map[string]*stabilityState
}

func (w *StabilityWatch) decayPenaltyLocked(st *stabilityState, now time.Time) float64 {
	if st.penalty <= 0 {
		return 0
	}
	if !now.After(st.updatedAt) {
		return st.penalty
	}
	elapsed := now.Sub(st.updatedAt)
	if elapsed >= stabilityEntryTTL {
		st.penalty = 0
		st.updatedAt = now
		return 0
	}
	st.penalty *= math.Exp(-math.Ln2 * float64(elapsed) / float64(stabilityHalfLife))
	if st.penalty < 0.005 {
		st.penalty = 0
	}
	st.updatedAt = now
	return st.penalty
}

func (w *StabilityWatch) ensureNodeLocked(node string, now time.Time) *stabilityState {
	if w.nodes == nil {
		w.nodes = make(map[string]*stabilityState)
	}
	if st := w.nodes[node]; st != nil {
		return st
	}
	if len(w.nodes) >= stabilityNodeLimit {
		oldest := now
		for _, st := range w.nodes {
			if st.updatedAt.Before(oldest) {
				oldest = st.updatedAt
			}
		}
		cutoff := oldest.Add(now.Sub(oldest) / 8)
		for k, st := range w.nodes {
			if !st.updatedAt.After(cutoff) {
				delete(w.nodes, k)
			}
		}
	}
	st := &stabilityState{updatedAt: now}
	w.nodes[node] = st
	return st
}

// NoteTransition observes a node's health-check liveness. Only an alive -> down
// transition adds a flapping penalty so nodes that stay steady are untouched.
func (w *StabilityWatch) NoteTransition(node string, alive bool, now time.Time) {
	if node == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	st := w.ensureNodeLocked(node, now)
	if !st.hasAlive {
		st.hasAlive = true
		st.knownAlive = alive
		st.updatedAt = now
		return
	}
	if st.knownAlive == alive {
		return
	}
	w.decayPenaltyLocked(st, now)
	st.knownAlive = alive
	if !alive {
		st.penalty = min(1.0-stabilityMinFactor, st.penalty+stabilityTransitionDrop)
	}
	st.updatedAt = now
}

// NoteFailure applies a mild stability penalty when a node fails a dial or
// suffers a connection-level failure.
func (w *StabilityWatch) NoteFailure(node string, now time.Time) {
	if node == "" {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	st := w.ensureNodeLocked(node, now)
	w.decayPenaltyLocked(st, now)
	st.penalty = min(1.0-stabilityMinFactor, st.penalty+stabilityFailureDrop)
	st.updatedAt = now
}

// Factor returns the node's current stability multiplier in [0.5, 1.0].
func (w *StabilityWatch) Factor(node string, now time.Time) float64 {
	if node == "" {
		return 1.0
	}
	w.mu.RLock()
	st := w.nodes[node]
	if st == nil || st.penalty <= 0 {
		w.mu.RUnlock()
		return 1.0
	}
	penalty := st.penalty
	updatedAt := st.updatedAt
	w.mu.RUnlock()

	if !now.After(updatedAt) {
		return max(stabilityMinFactor, 1.0-penalty)
	}
	elapsed := now.Sub(updatedAt)
	if elapsed >= stabilityEntryTTL {
		return 1.0
	}
	decayed := penalty * math.Exp(-math.Ln2*float64(elapsed)/float64(stabilityHalfLife))
	if decayed < 0.005 {
		return 1.0
	}
	return max(stabilityMinFactor, 1.0-decayed)
}

// Reset clears stability tracking for node (or all nodes when node is empty).
func (w *StabilityWatch) Reset(node string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if node == "" {
		clear(w.nodes)
		return
	}
	delete(w.nodes, node)
}
