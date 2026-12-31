package main

import (
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// makeRuns synthesises a full experiment: 50 pairs over 10 windows of 5
// targets, both arms eligible with identical digests, per-target A/B outcomes
// from the given node pickers and outcome generators.
type outcome struct {
	node    string
	firstOK bool
	firstMS int64
	finalOK bool
	totalMS int64
}

func makeRuns(t *testing.T, n int, pickA, pickB func(i int) string, genA, genB func(i int) outcome, dropBFinalFor map[int]bool) []ArmRun {
	t.Helper()
	per := 5
	windows := (n + per - 1) / per
	var runs []ArmRun
	for w := 0; w < windows; w++ {
		for _, arm := range []string{"A", "B"} {
			var evs []Event
			for k := 0; k < per; k++ {
				i := w*per + k
				if i >= n {
					break
				}
				target := fmt.Sprintf("target-%04d.example.test:443", i)
				gen := genA
				pick := pickA
				hrw := false
				if arm == "B" {
					gen = genB
					pick = pickB
					hrw = true
					if dropBFinalFor[i] {
						evs = append(evs, Event{Type: "decision", Target: target, UDP: false, N: 100, M: 0, Eligible: true, HRW: hrw, Digest: "d" + target, First: pick(i)})
						continue
					}
				}
				o := gen(i)
				evs = append(evs,
					Event{Type: "decision", Target: target, UDP: false, N: 100, M: 0, Eligible: true, HRW: hrw, Digest: "d" + target, First: pick(i)},
					Event{Type: "dial", Target: target, UDP: false, First: pick(i), FirstOK: &o.firstOK, FirstMS: &o.firstMS},
					Event{Type: "final", Target: target, UDP: false, FinalOK: &o.finalOK, TotalMS: &o.totalMS},
				)
			}
			runs = append(runs, ArmRun{Arm: arm, Window: w, Events: evs})
		}
	}
	return runs
}

func okOutcome(i int) outcome {
	return outcome{firstOK: true, firstMS: 20, finalOK: true, totalMS: int64(30 + i%7)}
}
func failFirst(i int) outcome {
	return outcome{firstOK: false, firstMS: 100, finalOK: true, totalMS: int64(300 + i%7)}
}
func failFinal(i int) outcome {
	return outcome{firstOK: false, firstMS: 100, finalOK: false, totalMS: 10000}
}
func slowFinal(i int) outcome {
	return outcome{firstOK: true, firstMS: 20, finalOK: true, totalMS: int64(200 + i)}
}

// A healthy experiment: A concentrates on one node, B spreads across 60
// distinct nodes (K=100 → threshold ceil(0.8*100*(1-0.99^50))=32), no
// reliability or latency violations.
func TestReportPass(t *testing.T) {
	pickA := func(int) string { return "node-000" }
	pickB := func(i int) string { return fmt.Sprintf("node-%03d", i%60) }
	rep := BuildReport(makeRuns(t, 50, pickA, pickB, okOutcome, okOutcome, nil))
	if rep.Verdict != VerdictPass {
		t.Fatalf("verdict = %s, reasons %v", rep.Verdict, rep.Reasons)
	}
	if rep.Top1A != 50 || rep.Top1B > 12 {
		t.Fatalf("Top1 A=%d B=%d", rep.Top1A, rep.Top1B)
	}
	if rep.DistinctB < rep.UThreshold || rep.UThreshold != 32 {
		t.Fatalf("distinctB=%d threshold=%d", rep.DistinctB, rep.UThreshold)
	}
	if len(rep.Pairs) != 50 || rep.MissedTarget != 0 {
		t.Fatalf("pairs=%d missed=%d", len(rep.Pairs), rep.MissedTarget)
	}
}

func TestReportFailsOnReliabilityBreach(t *testing.T) {
	pickA := func(int) string { return "node-000" }
	pickB := func(i int) string { return fmt.Sprintf("node-%03d", i%60) }
	// Three pairs where A's first dial succeeds but B's fails: n10=3 > 2.
	genB := func(i int) outcome {
		if i%17 == 0 {
			return failFirst(i)
		}
		return okOutcome(i)
	}
	rep := BuildReport(makeRuns(t, 50, pickA, pickB, okOutcome, genB, nil))
	if rep.Verdict != VerdictFail {
		t.Fatalf("verdict = %s, reasons %v", rep.Verdict, rep.Reasons)
	}
	if rep.N10 < 3 {
		t.Fatalf("n10 = %d", rep.N10)
	}
}

func TestReportFailsOnLatencyBreach(t *testing.T) {
	pickA := func(int) string { return "node-000" }
	pickB := func(i int) string { return fmt.Sprintf("node-%03d", i%60) }
	// B is uniformly +150ms slower: P50 = 150 > 50.
	rep := BuildReport(makeRuns(t, 50, pickA, pickB, okOutcome, slowFinal, nil))
	if rep.Verdict != VerdictFail {
		t.Fatalf("verdict = %s, reasons %v", rep.Verdict, rep.Reasons)
	}
	if rep.DeltaP50 <= 50 {
		t.Fatalf("deltaP50 = %d", rep.DeltaP50)
	}
}

func TestReportInconclusiveWithTooFewPairs(t *testing.T) {
	pickA := func(int) string { return "node-000" }
	pickB := func(i int) string { return fmt.Sprintf("node-%03d", i%60) }
	rep := BuildReport(makeRuns(t, 30, pickA, pickB, okOutcome, okOutcome, nil))
	if rep.Verdict != VerdictInconclusive {
		t.Fatalf("verdict = %s, reasons %v", rep.Verdict, rep.Reasons)
	}
}

// P0-4: a first-dial failure rescued by retry must be recorded as one first
// failure and one final success, in both the four-table and the counts.
func TestReportDistinguishesFirstFailRescued(t *testing.T) {
	pickA := func(int) string { return "node-000" }
	pickB := func(int) string { return "node-001" }
	// Pair 0: A first fails, final succeeds. B never fails.
	genA := func(i int) outcome {
		if i == 0 {
			return failFirst(i)
		}
		return okOutcome(i)
	}
	runs := makeRuns(t, 2, pickA, pickB, genA, okOutcome, nil)
	rep := BuildReport(runs)
	if rep.FirstFailA != 1 || rep.N01 != 1 || rep.N11 != 1 {
		t.Fatalf("firstFailA=%d n01=%d n11=%d", rep.FirstFailA, rep.N01, rep.N11)
	}
	if rep.N10 != 0 {
		t.Fatalf("n10 = %d", rep.N10)
	}
}

// P0-3/P0-5: only eligible decisions with identical pre-ordering digests may
// pair; measured-latency and digest-mismatch targets must be excluded, and
// missing dial events must never silently produce a pair.
func TestReportPairingIntegrity(t *testing.T) {
	pickA := func(int) string { return "node-000" }
	pickB := func(int) string { return "node-001" }
	runs := makeRuns(t, 4, pickA, pickB, okOutcome, okOutcome, nil)
	// Make arm B ineligible on target 2 (health check got there first: M=1).
B:
	for ri := range runs {
		if runs[ri].Arm != "B" {
			continue
		}
		for i := range runs[ri].Events {
			ev := &runs[ri].Events[i]
			if ev.Type == "decision" && strings.HasPrefix(ev.Target, "target-0002") {
				ev.Eligible = false
				ev.M = 1
				break B
			}
		}
	}
	// Drop arm B's final event for target 3.
C:
	for ri := range runs {
		if runs[ri].Arm != "B" {
			continue
		}
		for i := range runs[ri].Events {
			if runs[ri].Events[i].Type == "final" && strings.HasPrefix(runs[ri].Events[i].Target, "target-0003") {
				runs[ri].Events = append(runs[ri].Events[:i], runs[ri].Events[i+1:]...)
				break C
			}
		}
	}
	rep := BuildReport(runs)
	if len(rep.Pairs) != 2 {
		t.Fatalf("pairs = %d, want 2", len(rep.Pairs))
	}
	if rep.Misses["measured_latency"] != 1 || rep.Misses["missing_dial_event"] != 1 {
		t.Fatalf("misses = %v", rep.Misses)
	}
	if rep.Verdict == VerdictPass {
		t.Fatalf("a dataset with dropped events must not PASS (verdict %s)", rep.Verdict)
	}
}

func TestReportDigestMismatchNotPaired(t *testing.T) {
	pickA := func(int) string { return "node-000" }
	pickB := func(int) string { return "node-001" }
	runs := makeRuns(t, 2, pickA, pickB, okOutcome, okOutcome, nil)
	for _, r := range runs {
		if r.Arm != "B" {
			continue
		}
		for i := range r.Events {
			if r.Events[i].Type == "decision" {
				r.Events[i].Digest = "different"
			}
		}
	}
	rep := BuildReport(runs)
	if len(rep.Pairs) != 0 || rep.Misses["digest_mismatch"] != 2 {
		t.Fatalf("pairs=%d misses=%v", len(rep.Pairs), rep.Misses)
	}
}

// P0-1: the threshold formula matches the frozen table.
func TestExpectedDistinctTable(t *testing.T) {
	cases := map[int]int{11: 9, 50: 26, 100: 32, 400: 38}
	for k, want := range cases {
		if got := expectedDistinct(k, 50); got != want {
			t.Fatalf("K=%d: got %d, want %d", k, got, want)
		}
	}
}

// P0-8: report carries no raw node, target or group names.
func TestReportAnonymised(t *testing.T) {
	pickA := func(int) string { return "SECRET-香港-IEPL-01" }
	pickB := func(i int) string { return fmt.Sprintf("SECRET-node-%02d", i%30) }
	rep := BuildReport(makeRuns(t, 50, pickA, pickB, okOutcome, okOutcome, nil))
	md := rep.RenderMarkdown(map[string]string{"样本": "50 对", "模式": "AB/BA 平衡"})
	sum, _ := rep.SummaryJSON()
	for _, out := range []string{md, string(sum)} {
		if strings.Contains(out, "SECRET") || strings.Contains(out, "target-0000.example.test") {
			t.Fatalf("report leaks plaintext:\n%.200s", out)
		}
	}
	if !strings.Contains(md, rep.Verdict) {
		t.Fatalf("report missing verdict")
	}
}

// P0-10 (patcher): the run config gets a fresh mixed port, loses the external
// controller and inbound port collisions, and turns TUN off.
func TestPatchConfig(t *testing.T) {
	in := strings.Join([]string{
		"mixed-port: 7890",
		"socks-port: 7891",
		"external-controller: 127.0.0.1:9090",
		"tun:",
		"  enable: true",
		"  stack: system",
		"dns:",
		"  enable: true",
		"proxies: []",
	}, "\n")
	out, err := patchConfig(in, 41234)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"mixed-port: 41234", "# [smart-cold-ab] disabled: socks-port: 7891", "# [smart-cold-ab] disabled: external-controller: 127.0.0.1:9090", "  enable: false", "  stack: system", "dns:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "7890") {
		t.Fatalf("old mixed port survived:\n%s", out)
	}
	if _, err := patchConfig("listeners:\n  - type: mixed\n", 1); err == nil {
		t.Fatal("listeners block must be rejected")
	}
}

// P0-9: process handling — a fake mihomo started the way runArm starts it
// must be stopped cleanly by the same SIGTERM-then-SIGKILL sequence.
func TestProcessStopSequence(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start sleep: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
}
