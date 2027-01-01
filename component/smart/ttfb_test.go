package smart

import (
	"testing"
	"time"
)

func TestTTFBWatchDetectsSlowNodeAndSiteSlow(t *testing.T) {
	var w TTFBWatch
	now := time.Now()
	site := "api.example.com"

	// Baseline fast sample: 200ms
	if v, _ := w.Note(site, "node-a", 200*time.Millisecond, now); v != TTFBFine {
		t.Fatalf("baseline verdict = %v, want fine", v)
	}

	// Below floor (2s < 2.5s) does not trigger.
	for i := 0; i < 5; i++ {
		if v, _ := w.Note(site, "node-a", 2000*time.Millisecond, now.Add(time.Duration(i)*time.Second)); v != TTFBFine {
			t.Fatalf("below-floor sample triggered %v", v)
		}
	}

	// 4 consecutive slow samples (>= 2.5s and >= 4*200ms) rule out node-a.
	for i := 0; i < ttfbSlowStrikes-1; i++ {
		if v, _ := w.Note(site, "node-a", 3*time.Second, now.Add(time.Duration(10+i)*time.Second)); v != TTFBFine {
			t.Fatalf("strike %d verdict = %v, want fine", i+1, v)
		}
	}
	if v, _ := w.Note(site, "node-a", 3*time.Second, now.Add(20*time.Second)); v != TTFBNodeSlow {
		t.Fatalf("final strike verdict = %v, want TTFBNodeSlow", v)
	}
	if !w.Slow(site, "node-a", now.Add(time.Minute)) {
		t.Fatal("expected node-a to be ruled slow")
	}
	if rules := w.ActiveRules(now.Add(time.Minute)); len(rules) != 1 || rules[0].Node != "node-a" {
		t.Fatalf("unexpected ActiveRules: %+v", rules)
	}

	// Second node equally slow => site itself is slow, releasing node-a.
	if v, _ := w.Note(site, "node-b", 3500*time.Millisecond, now.Add(2*time.Minute)); v != TTFBSiteSlow {
		t.Fatalf("second slow node verdict = %v, want TTFBSiteSlow", v)
	}
	if w.Slow(site, "node-a", now.Add(2*time.Minute)) {
		t.Fatal("expected node-a ruling to be released on site slow")
	}
}
