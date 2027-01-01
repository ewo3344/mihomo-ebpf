package smart

import (
	"testing"
	"time"
)

func TestStabilityWatchTransitionsAndDecay(t *testing.T) {
	var w StabilityWatch
	now := time.Now()

	if got := w.Factor("node-a", now); got != 1.0 {
		t.Fatalf("unknown node factor = %v, want 1.0", got)
	}

	// Steady alive stays 1.0.
	w.NoteTransition("node-a", true, now)
	w.NoteTransition("node-a", true, now.Add(time.Minute))
	if got := w.Factor("node-a", now.Add(time.Minute)); got != 1.0 {
		t.Fatalf("steady alive factor = %v, want 1.0", got)
	}

	// Alive -> down transition penalizes.
	w.NoteTransition("node-a", false, now.Add(2*time.Minute))
	f1 := w.Factor("node-a", now.Add(2*time.Minute))
	if f1 >= 1.0 || f1 < stabilityMinFactor {
		t.Fatalf("after drop factor = %v, want in [%v, 1.0)", f1, stabilityMinFactor)
	}

	// Repeated flapping clamps at floor.
	last := now
	for i := 0; i < 10; i++ {
		w.NoteTransition("node-a", true, now.Add(time.Duration(3+i*2)*time.Minute))
		last = now.Add(time.Duration(4+i*2) * time.Minute)
		w.NoteTransition("node-a", false, last)
	}
	if got := w.Factor("node-a", last); got != stabilityMinFactor {
		t.Fatalf("flapping node factor = %v, want floor %v", got, stabilityMinFactor)
	}

	// Recovers after decay window.
	if got := w.Factor("node-a", now.Add(30*time.Hour)); got != 1.0 {
		t.Fatalf("decayed node factor = %v, want 1.0", got)
	}

	// Failure penalty and reset.
	w.NoteFailure("node-b", now)
	if got := w.Factor("node-b", now); got >= 1.0 {
		t.Fatalf("after failure factor = %v, want < 1.0", got)
	}
	w.Reset("node-b")
	if got := w.Factor("node-b", now); got != 1.0 {
		t.Fatalf("after reset factor = %v, want 1.0", got)
	}
}
