package smart

import (
	"sync"
	"sync/atomic"
	"time"
)

const (
	ttfbSlowFactor  = 4
	ttfbSlowFloor   = 2500 * time.Millisecond
	ttfbSlowStrikes = 4
	ttfbNodeTTL     = 30 * time.Minute
	ttfbStrikeTTL   = 60 * time.Minute
	ttfbBestTTL     = 24 * time.Hour
	ttfbSiteLimit   = 2048
)

// TTFBVerdict is what one first-byte latency sample changed.
type TTFBVerdict int

const (
	TTFBFine TTFBVerdict = iota
	TTFBNodeSlow
	TTFBSiteSlow
)

// TTFBWatch compares a node's TCP time-to-first-byte for a site against the
// site's best sample within the last 24h, catching nodes that complete TCP/TLS
// handshakes quickly yet stall before returning the first response byte.
// Zero value is ready to use.
type TTFBWatch struct {
	ruledUntil atomic.Int64

	mu    sync.RWMutex
	sites map[string]*ttfbSite
}

type ttfbSite struct {
	best   time.Duration
	bestAt time.Time
	used   time.Time
	nodes  map[string]*ttfbNode
}

type ttfbNode struct {
	strikes  int
	struckAt time.Time
	until    time.Time
}

func (w *TTFBWatch) Note(site, node string, took time.Duration, now time.Time) (TTFBVerdict, time.Duration) {
	if site == "" || node == "" || took <= 0 {
		return TTFBFine, 0
	}

	w.mu.Lock()
	defer w.mu.Unlock()

	st := w.site(site, now)
	best := st.best
	if now.Sub(st.bestAt) > ttfbBestTTL {
		best = 0
	}
	if best == 0 || took < best {
		st.best, st.bestAt = took, now
	}

	if best == 0 || took < ttfbSlowFloor || took < ttfbSlowFactor*best {
		delete(st.nodes, node)
		return TTFBFine, best
	}

	for other, state := range st.nodes {
		if other != node && state.until.After(now) {
			clear(st.nodes)
			st.best, st.bestAt = took, now
			return TTFBSiteSlow, best
		}
	}

	state := st.nodes[node]
	if state == nil {
		if st.nodes == nil {
			st.nodes = make(map[string]*ttfbNode)
		}
		state = &ttfbNode{}
		st.nodes[node] = state
	}
	if state.until.After(now) {
		return TTFBFine, best
	}
	if now.Sub(state.struckAt) > ttfbStrikeTTL {
		state.strikes = 0
	}
	state.strikes++
	state.struckAt = now
	if state.strikes < ttfbSlowStrikes {
		return TTFBFine, best
	}
	state.strikes = ttfbSlowStrikes - 1
	state.until = now.Add(ttfbNodeTTL)
	if w.ruledUntil.Load() < state.until.UnixNano() {
		w.ruledUntil.Store(state.until.UnixNano())
	}
	return TTFBNodeSlow, best
}

func (w *TTFBWatch) SlowNodes(site string, now time.Time) map[string]bool {
	if w.ruledUntil.Load() <= now.UnixNano() {
		return nil
	}
	w.mu.RLock()
	defer w.mu.RUnlock()

	var slow map[string]bool
	if st := w.sites[site]; st != nil {
		for node, state := range st.nodes {
			if state.until.After(now) {
				if slow == nil {
					slow = make(map[string]bool)
				}
				slow[node] = true
			}
		}
	}
	return slow
}

func (w *TTFBWatch) Slow(site, node string, now time.Time) bool {
	if w.ruledUntil.Load() <= now.UnixNano() {
		return false
	}
	w.mu.RLock()
	defer w.mu.RUnlock()

	if st := w.sites[site]; st != nil {
		if state := st.nodes[node]; state != nil {
			return state.until.After(now)
		}
	}
	return false
}

func (w *TTFBWatch) ActiveRules(now time.Time) []BlockedEntry {
	if w.ruledUntil.Load() <= now.UnixNano() {
		return nil
	}
	w.mu.RLock()
	defer w.mu.RUnlock()

	var entries []BlockedEntry
	for site, st := range w.sites {
		for node, state := range st.nodes {
			if state.until.After(now) {
				entries = append(entries, BlockedEntry{
					Node:   node,
					Target: site,
					Reason: DecisionSlowTTFB,
					Until:  state.until,
				})
			}
		}
	}
	return entries
}

func (w *TTFBWatch) ClearSite(site string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	st := w.sites[site]
	if st == nil {
		return 0
	}
	cleared := len(st.nodes)
	delete(w.sites, site)
	return cleared
}

func (w *TTFBWatch) ClearNode(node string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	cleared := 0
	for _, st := range w.sites {
		if _, ok := st.nodes[node]; ok {
			delete(st.nodes, node)
			cleared++
		}
	}
	return cleared
}

func (w *TTFBWatch) ClearAll() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	cleared := 0
	for _, st := range w.sites {
		cleared += len(st.nodes)
	}
	clear(w.sites)
	w.ruledUntil.Store(0)
	return cleared
}

func (w *TTFBWatch) site(site string, now time.Time) *ttfbSite {
	if st := w.sites[site]; st != nil {
		st.used = now
		return st
	}
	if w.sites == nil {
		w.sites = make(map[string]*ttfbSite)
	}
	if len(w.sites) >= ttfbSiteLimit {
		oldest := now
		for _, st := range w.sites {
			if st.used.Before(oldest) {
				oldest = st.used
			}
		}
		cutoff := oldest.Add(now.Sub(oldest) / 8)
		for name, st := range w.sites {
			if !st.used.After(cutoff) {
				delete(w.sites, name)
			}
		}
	}
	st := &ttfbSite{used: now}
	w.sites[site] = st
	return st
}
