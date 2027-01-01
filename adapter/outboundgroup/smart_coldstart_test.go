package outboundgroup

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"github.com/metacubex/mihomo/component/smart"
	C "github.com/metacubex/mihomo/constant"
)

// coldStartProxy stands for a subscription node: alive until its provider
// health check says otherwise, but carrying no measured latency until that
// check actually runs. delay == missingDelay is the never-measured state.
type coldStartProxy struct {
	C.Proxy
	name     string
	provider string
	alive    bool
	delay    uint16
	udp      bool
}

func (p coldStartProxy) Name() string                      { return p.name }
func (p coldStartProxy) AliveForTestUrl(string) bool       { return p.alive }
func (p coldStartProxy) LastDelayForTestUrl(string) uint16 { return p.delay }
func (p coldStartProxy) ProxyInfo() C.ProxyInfo            { return C.ProxyInfo{ProviderName: p.provider} }
func (p coldStartProxy) SupportUDP() bool                  { return p.udp }
func (p coldStartProxy) Type() C.AdapterType               { return C.Http }
func (p coldStartProxy) Addr() string                      { return p.name + ".addr" }

func coldStartGroup(t *testing.T, name string) *Smart {
	t.Helper()
	smart.InitCache()
	smart.InitQueue()
	s := &Smart{
		GroupBase:  NewGroupBase(GroupBaseOption{Name: name}),
		store:      &smart.Store{},
		exitWatch:  smart.NewExitWatcher(smart.ExitWatcherOptions{Name: name, Config: "test"}),
		testUrl:    testUrl,
		configName: "test",
	}
	return s
}

func coldStartProxies(count int) []C.Proxy {
	proxies := make([]C.Proxy, 0, count)
	for i := range count {
		proxies = append(proxies, coldStartProxy{
			name:     fmt.Sprintf("node-%03d", i),
			provider: fmt.Sprintf("prov-%d", i%4),
			alive:    true,
			delay:    missingDelay,
			udp:      true,
		})
	}
	return proxies
}

func coldStartTarget(i int) (*C.Metadata, string) {
	metadata := request("user", fmt.Sprintf("t%d.example.com", i))
	metadata.SmartTarget = metadata.Host
	return metadata, metadata.Host
}

func firstPick(s *Smart, metadata *C.Metadata, wildcard string, isUDP bool, all []C.Proxy, cold bool) string {
	selected, _ := s.filterProxies(metadata, wildcard, nil, nil, all, maxSelected, isUDP, cold)
	if len(selected) == 0 {
		return ""
	}
	return selected[0].Name()
}

// P0-1 baseline: without the cold-start ordering every target is handed the
// same first node, because equal missing delays fall through to subscription
// order.
func TestColdStartBaselineConcentratesOnTheFirstNode(t *testing.T) {
	s := coldStartGroup(t, fmt.Sprintf("cold-baseline-%d", capabilityTestSequence.Add(1)))
	all := coldStartProxies(400)

	picks := map[string]int{}
	for i := range 200 {
		metadata, wildcard := coldStartTarget(i)
		picks[firstPick(s, metadata, wildcard, false, all, false)]++
	}
	if len(picks) != 1 || picks["node-000"] != 200 {
		t.Fatalf("the baseline should send every cold target to node-000, got %v", picks)
	}
}

// P0-2: with the rendezvous ordering the first dials are spread across the
// pool, still without a single extra probe.
func TestColdStartHashSpreadsFirstPicks(t *testing.T) {
	s := coldStartGroup(t, fmt.Sprintf("cold-spread-%d", capabilityTestSequence.Add(1)))
	all := coldStartProxies(400)

	picks := map[string]int{}
	for i := range 1000 {
		metadata, wildcard := coldStartTarget(i)
		picks[firstPick(s, metadata, wildcard, false, all, true)]++
	}
	if len(picks) < 320 {
		t.Fatalf("only %d distinct nodes were picked first, want at least 320", len(picks))
	}
	counts := make([]int, 0, len(picks))
	for _, c := range picks {
		counts = append(counts, c)
	}
	slices.Sort(counts)
	slices.Reverse(counts)
	if counts[0] > 20 {
		t.Fatalf("the most picked node was first %d times, want at most 20", counts[0])
	}
	top10 := 0
	for _, c := range counts[:10] {
		top10 += c
	}
	if top10 > 100 {
		t.Fatalf("the top 10 nodes were first %d times in total, want at most 100", top10)
	}
}

// P0-3: the ordering is stable against input shuffles, and removals and
// additions shift it the way rendezvous hashing promises.
func TestColdStartHashIsStableUnderShuffleAndMembershipChanges(t *testing.T) {
	s := coldStartGroup(t, fmt.Sprintf("cold-stable-%d", capabilityTestSequence.Add(1)))
	all := coldStartProxies(120)

	for i := range 25 {
		metadata, wildcard := coldStartTarget(i)
		base, _ := s.filterProxies(metadata, wildcard, nil, nil, all, maxSelected, false, true)
		baseNames := namesOf(base)

		rng := rand.New(rand.NewSource(int64(i)))
		for range 20 {
			shuffled := slices.Clone(all)
			rng.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
			selected, _ := s.filterProxies(metadata, wildcard, nil, nil, shuffled, maxSelected, false, true)
			if !slices.Equal(namesOf(selected), baseNames) {
				t.Fatalf("target %d reordered after an input shuffle: %v vs %v", i, namesOf(selected), baseNames)
			}
		}

		// removing the favourite hands the lead to the runner-up
		withoutFirst := slices.DeleteFunc(slices.Clone(all), func(p C.Proxy) bool { return p.Name() == baseNames[0] })
		after, _ := s.filterProxies(metadata, wildcard, nil, nil, withoutFirst, maxSelected, false, true)
		if after[0].Name() != baseNames[1] {
			t.Fatalf("target %d: removing the favourite made %q first, want the runner-up %q", i, after[0].Name(), baseNames[1])
		}

		// removing a lesser candidate leaves the favourite in place
		withoutOther := slices.DeleteFunc(slices.Clone(all), func(p C.Proxy) bool { return p.Name() == baseNames[len(baseNames)-1] })
		kept, _ := s.filterProxies(metadata, wildcard, nil, nil, withoutOther, maxSelected, false, true)
		if kept[0].Name() != baseNames[0] {
			t.Fatalf("target %d: removing a lesser candidate moved the favourite to %q", i, kept[0].Name())
		}

		// a new member may take a slot in the top 10, but it must not
		// reorder the old ones that stay
		added := append(slices.Clone(all), coldStartProxy{name: "node-new", provider: "prov-9", alive: true, delay: missingDelay, udp: true})
		grown, _ := s.filterProxies(metadata, wildcard, nil, nil, added, maxSelected, false, true)
		oldOrder := make([]string, 0, len(baseNames))
		for _, name := range namesOf(grown) {
			if name != "node-new" {
				oldOrder = append(oldOrder, name)
			}
		}
		want := baseNames
		if len(oldOrder) < len(want) {
			want = want[:len(oldOrder)]
		}
		if !slices.Equal(oldOrder, want) {
			t.Fatalf("target %d: adding a node reordered the old ones: %v vs %v", i, oldOrder, want)
		}
	}
}

// P0-6: two groups, and TCP versus UDP in one group, order independently.
func TestColdStartHashIsolatesGroupsTargetsAndNetworks(t *testing.T) {
	a := coldStartGroup(t, fmt.Sprintf("cold-iso-a-%d", capabilityTestSequence.Add(1)))
	b := coldStartGroup(t, fmt.Sprintf("cold-iso-b-%d", capabilityTestSequence.Add(1)))
	all := coldStartProxies(400)

	differentGroups, differentNetworks := 0, 0
	const targets = 1000
	for i := range targets {
		metadata, wildcard := coldStartTarget(i)
		if firstPick(a, metadata, wildcard, false, all, true) != firstPick(b, metadata, wildcard, false, all, true) {
			differentGroups++
		}
		if firstPick(a, metadata, wildcard, false, all, true) != firstPick(a, metadata, wildcard, true, all, true) {
			differentNetworks++
		}
	}
	if differentGroups*100 < targets*95 {
		t.Fatalf("two groups agreed on the first pick %d/%d times, want at most 5%%", targets-differentGroups, targets)
	}
	if differentNetworks*100 < targets*95 {
		t.Fatalf("tcp and udp agreed on the first pick %d/%d times, want at most 5%%", targets-differentNetworks, targets)
	}
}

// P0-4: a node the hard filters ruled out never leads a cold dial, no matter
// how high its hash score.
func TestColdStartHashNeverPicksFilteredNodes(t *testing.T) {
	s := coldStartGroup(t, fmt.Sprintf("cold-filtered-%d", capabilityTestSequence.Add(1)))
	const config = "test"
	target := "blocked.example.com"

	all := coldStartProxies(400)
	all[7] = coldStartProxy{name: "node-007", provider: "prov-3", alive: false, delay: missingDelay, udp: true}
	all[9] = coldStartProxy{name: "node-009", provider: "prov-1", alive: true, delay: missingDelay, udp: false}

	s.store.UpdateBlockedNodesCache(s.Name(), config, map[string]*smart.NodeState{
		"node-011": {Name: "node-011", BlockedUntil: time.Now().Add(time.Hour).Unix()},
	})
	s.store.UpdateHostStatus(s.Name(), config, target, &C.Metadata{WildcardTarget: target},
		"node-013", 1, 1_000, true, true, smart.BlockNoResponse, 0)
	s.transfers.Note(target, "node-017", megabyteSlow, time.Now())
	s.transfers.Note(target, "node-017", megabyteSlow, time.Now())
	s.transfers.Note(target, "node-017", megabyteSlow, time.Now())

	excluded := map[string]bool{
		"node-007": true, "node-009": true, "node-011": true, "node-013": true, "node-017": true,
	}
	metadata := request("user", target)
	metadata.SmartTarget = target
	for range 100 {
		selected, _ := s.filterProxies(metadata, target, nil, nil, all, maxSelected, false, true)
		if len(selected) < maxSelected {
			t.Fatalf("only %d candidates survived the hard filters, want %d", len(selected), maxSelected)
		}
		for _, p := range selected {
			if excluded[p.Name()] {
				t.Fatalf("a filtered node %q was selected", p.Name())
			}
		}
	}

	// UDP asks: a node without UDP support must stay out even under UDP
	udpSelected, _ := s.filterProxies(metadata, target, nil, nil, all, maxSelected, true, true)
	for _, p := range udpSelected {
		if !p.SupportUDP() {
			t.Fatalf("udp dial was given %q which does not support udp", p.Name())
		}
	}
}

// P0-5: the ordering only applies to the full cold start; every other path
// keeps the behaviour it had at 4b8ab69f.
func TestColdStartHashDoesNotTriggerOutsideTheColdPath(t *testing.T) {
	s := coldStartGroup(t, fmt.Sprintf("cold-scoped-%d", capabilityTestSequence.Add(1)))
	all := coldStartProxies(400)

	// N < coldStartMinPool: not a cold start
	small := coldStartProxies(coldStartMinPool - 1)
	metadata, wildcard := coldStartTarget(1)
	selected, _ := s.filterProxies(metadata, wildcard, nil, nil, small, maxSelected, false, true)
	if selected[0].Name() != "node-000" {
		t.Fatalf("a pool of %d nodes should keep subscription order, got %q first", coldStartMinPool-1, selected[0].Name())
	}

	// Small region pool (e.g. 5 nodes >= coldStartMinPool) still spreads.
	medium := coldStartProxies(5)
	seenMedium := map[string]bool{}
	for i := range 30 {
		md, wc := coldStartTarget(i)
		got, _ := s.filterProxies(md, wc, nil, nil, medium, maxSelected, false, true)
		seenMedium[got[0].Name()] = true
	}
	if len(seenMedium) < 3 {
		t.Fatalf("small pool of 5 nodes should spread cold starts, got %d distinct picks: %v", len(seenMedium), seenMedium)
	}

	// policy-priority tiers still dominate during cold start, while HRW spreads within a tier.
	prioGroup := coldStartGroup(t, fmt.Sprintf("cold-prio-%d", capabilityTestSequence.Add(1)))
	prioGroup.applyPolicyPriority("node-00[0-3]:2.0")
	tierSeen := map[string]bool{}
	for i := range 30 {
		md, wc := coldStartTarget(i)
		got, _ := prioGroup.filterProxies(md, wc, nil, nil, all, maxSelected, false, true)
		tierSeen[got[0].Name()] = true
		if got[0].Name() > "node-003" {
			t.Fatalf("cold-start HRW bypassed priority tier: picked %q first", got[0].Name())
		}
	}
	if len(tierSeen) < 2 {
		t.Fatalf("cold-start HRW should spread within the top priority tier, got %v", tierSeen)
	}

	// one measured latency: the measured node leads, the hash stays out
	measured := slices.Clone(all)
	measured[350] = coldStartProxy{name: "node-350", provider: "prov-2", alive: true, delay: 42, udp: true}
	selected, _ = s.filterProxies(metadata, wildcard, nil, nil, measured, maxSelected, false, true)
	if selected[0].Name() != "node-350" {
		t.Fatalf("the only measured node should lead, got %q", selected[0].Name())
	}

	// no target: no ordering
	empty := request("user", "")
	empty.SmartTarget = ""
	selected, _ = s.filterProxies(empty, "", nil, nil, all, maxSelected, false, true)
	if selected[0].Name() != "node-000" {
		t.Fatalf("an empty target should keep subscription order, got %q first", selected[0].Name())
	}

	// not a cold start (nil weights = pinned list): the pinned order stands
	pinnedNames := []string{"node-005", "node-006"}
	selected, _ = s.filterProxies(metadata, wildcard, pinnedNames, nil, all, maxSelected, false, false)
	if len(selected) != 2 || selected[0].Name() != "node-005" || selected[1].Name() != "node-006" {
		t.Fatalf("a pinned list must pass through unchanged, got %v", namesOf(selected))
	}

	// coldStart flag off (a non-cold nil-weights fallback): subscription order
	selected, _ = s.filterProxies(metadata, wildcard, nil, nil, all, maxSelected, false, false)
	if selected[0].Name() != "node-000" {
		t.Fatalf("a non-cold nil-weights fallback should keep subscription order, got %q first", selected[0].Name())
	}
}

// Regression test: learned candidates (weights != nil) must still be padded
// with fallback nodes up to maxSelected so a dial failure on the preferred
// node can fail over instead of retrying the single learned node.
func TestLearnedWeightsStillPadFallbackCandidates(t *testing.T) {
	s := coldStartGroup(t, fmt.Sprintf("learned-pad-%d", capabilityTestSequence.Add(1)))
	all := coldStartProxies(40)
	metadata, wildcard := coldStartTarget(7)

	selected, _ := s.filterProxies(metadata, wildcard, []string{"node-005"}, []float64{1.0}, all, maxSelected, false, false)
	if len(selected) != maxSelected {
		t.Fatalf("learned list with weights must be padded to %d candidates for failover, got %d (%v)", maxSelected, len(selected), namesOf(selected))
	}
	if selected[0].Name() != "node-005" {
		t.Fatalf("learned node must stay first, got %q", selected[0].Name())
	}

	// Multiple learned nodes with weights keep their head order and still pad.
	selected, _ = s.filterProxies(metadata, wildcard, []string{"node-005", "node-006"}, []float64{1.0, 0.5}, all, maxSelected, false, false)
	if len(selected) != maxSelected {
		t.Fatalf("multi-node learned list with weights must be padded to %d candidates, got %d", maxSelected, len(selected))
	}
	if selected[0].Name() != "node-005" || selected[1].Name() != "node-006" {
		t.Fatalf("learned nodes must stay at the head, got %v", namesOf(selected[:2]))
	}
}

func namesOf(proxies []C.Proxy) []string {
	names := make([]string, len(proxies))
	for i, p := range proxies {
		names[i] = p.Name()
	}
	return names
}
