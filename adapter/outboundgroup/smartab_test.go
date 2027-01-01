//go:build smartab

package outboundgroup

import (
	"strings"
	"testing"
)

// P0-1: with SMART_AB_HRW=0 the experiment binary replays the pre-R2 cold
// start: every target converges on the first candidate, the exact baseline
// behaviour the R2 change replaced. With it on, the picks spread.
func TestSmartABSwitchReplaysBaselineWhenOff(t *testing.T) {
	t.Setenv("SMART_AB_HRW", "0")
	s := coldStartGroup(t, "ab-off")
	all := coldStartProxies(40)
	var firsts []string
	for i := 0; i < 40; i++ {
		md, target := coldStartTarget(i)
		p, _ := s.filterProxies(md, target, nil, nil, all, maxSelected, false, true)
		if len(p) == 0 {
			t.Fatalf("no proxies")
		}
		firsts = append(firsts, p[0].Name())
	}
	if firsts[0] != firsts[39] {
		t.Fatalf("HRW off should replay the concentrated baseline, got %q vs %q", firsts[0], firsts[39])
	}
}

func TestSmartABSwitchSpreadsWhenOn(t *testing.T) {
	t.Setenv("SMART_AB_HRW", "1")
	s := coldStartGroup(t, "ab-on")
	all := coldStartProxies(40)
	seen := map[string]bool{}
	for i := 0; i < 40; i++ {
		md, target := coldStartTarget(i)
		p, _ := s.filterProxies(md, target, nil, nil, all, maxSelected, false, true)
		if len(p) == 0 {
			t.Fatalf("no proxies")
		}
		seen[p[0].Name()] = true
	}
	if len(seen) < 20 {
		t.Fatalf("HRW on should spread, got %d distinct of 40", len(seen))
	}
}

// P0-3: the decision events must not claim eligibility for the five
// disqualifiers; N<=10, history and pins all keep eligible=false. Verified
// through the same JSONL contract the report consumes.
func TestSmartABRecordsEligibilityTruthfully(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SMART_AB_HRW", "1")
	t.Setenv("SMART_AB_LOG", dir+"/ab.jsonl")

	s := coldStartGroup(t, strings.ToLower("abTruth"))
	all := coldStartProxies(coldStartMinPool - 1) // below the trigger threshold
	md, target := coldStartTarget(0)
	p, _ := s.filterProxies(md, target, nil, nil, all, maxSelected, false, true)
	if len(p) == 0 {
		t.Fatal("no proxies")
	}
	evs := readABEvents(t, dir+"/ab.jsonl")
	if len(evs) == 0 {
		t.Fatal("no decision events written")
	}
	last := evs[len(evs)-1]
	if last.Type != "decision" || last.Eligible {
		t.Fatalf("N=10 must not be eligible: %+v", last)
	}
}
