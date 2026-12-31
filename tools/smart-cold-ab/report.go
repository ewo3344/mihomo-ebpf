package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
)

// Event is one line from the experiment build's JSONL log.
type Event struct {
	Type     string `json:"type"`
	Group    string `json:"group"`
	Target   string `json:"target"`
	UDP      bool   `json:"udp"`
	N        int    `json:"n"`
	M        int    `json:"m"`
	Eligible bool   `json:"eligible"`
	HRW      bool   `json:"hrw"`
	Digest   string `json:"digest"`
	First    string `json:"first"`
	FirstOK  *bool  `json:"first_ok"`
	FirstMS  *int64 `json:"first_ms"`
	FinalOK  *bool  `json:"final_ok"`
	TotalMS  *int64 `json:"total_ms"`
}

// ArmRun is everything one arm logged in one window.
type ArmRun struct {
	Arm    string // "A" (HRW off) or "B" (HRW on)
	Window int
	Events []Event
}

// ArmOutcome is the measured outcome of one arm for one target.
type ArmOutcome struct {
	Node    string // anonymised later
	FirstOK bool
	FirstMS int64
	FinalOK bool
	TotalMS int64
}

// Pair is one valid A/B pair on one target.
type Pair struct {
	Window int
	Target string
	K      int
	A      ArmOutcome
	B      ArmOutcome
}

// Report is the experiment verdict with its inputs.
type Report struct {
	Pairs        []Pair
	Misses       map[string]int
	MissedTarget int
	TotalTargets int

	Top1A, Top1B int
	DistinctB    int
	DistinctA    int
	KMin         int
	UThreshold   int

	FirstFailA, FirstFailB int
	N10, N01, N00, N11     int
	FinalFailA, FinalFailB int
	AOkBFailFinal          int

	DeltaP50, DeltaP90 int64
	Verdict            string
	Reasons            []string

	UniqueTargets int
}

const (
	VerdictPass         = "PASS"
	VerdictFail         = "FAIL"
	VerdictInconclusive = "INCONCLUSIVE"
)

// expectedDistinct is the 80% uniform-spread floor from the pre-registered
// formula: ceil(0.8*K*(1-(1-1/K)^n)).
func expectedDistinct(k, n int) int {
	if k <= 1 || n <= 0 {
		return 0
	}
	v := 0.8 * float64(k) * (1 - math.Pow(1-1/float64(k), float64(n)))
	return int(math.Ceil(v))
}

type armEvents struct {
	decision map[string]Event
	first    map[string]Event
	final    map[string]Event
	order    int
}

func splitEvents(run ArmRun) armEvents {
	out := armEvents{decision: map[string]Event{}, first: map[string]Event{}, final: map[string]Event{}}
	for _, ev := range run.Events {
		if ev.UDP {
			continue
		}
		switch ev.Type {
		case "decision":
			out.decision[ev.Target] = ev
		case "dial":
			out.first[ev.Target] = ev
		case "final":
			out.final[ev.Target] = ev
		}
	}
	return out
}

// BuildReport pairs the two arms per window and target and applies the
// pre-registered gates.
func BuildReport(runs []ArmRun) Report {
	rep := Report{Misses: map[string]int{}}
	type winKey struct {
		window int
		arm    string
	}
	byWin := map[winKey]armEvents{}
	targetsByWindow := map[int][]string{}
	allTargets := map[string]bool{}
	for _, run := range runs {
		ev := splitEvents(run)
		byWin[winKey{run.Window, run.Arm}] = ev
		if run.Arm == "A" {
			for t := range ev.decision {
				targetsByWindow[run.Window] = append(targetsByWindow[run.Window], t)
				allTargets[t] = true
			}
		}
	}
	rep.TotalTargets = len(allTargets)
	rep.UniqueTargets = len(allTargets)

	windows := make([]int, 0, len(targetsByWindow))
	for w := range targetsByWindow {
		windows = append(windows, w)
	}
	sort.Ints(windows)

	seenTarget := map[string]int{}
	for _, w := range windows {
		a, b := byWin[winKey{w, "A"}], byWin[winKey{w, "B"}]
		targets := append([]string{}, targetsByWindow[w]...)
		for t := range b.decision {
			if _, ok := a.decision[t]; !ok {
				targets = append(targets, t)
			}
		}
		sort.Strings(targets)
		for _, t := range targets {
			da, okA := a.decision[t]
			db, okB := b.decision[t]
			switch {
			case !okA || !okB:
				rep.Misses["missing_decision"]++
				rep.MissedTarget++
				continue
			case !da.Eligible:
				rep.Misses[ineligibleReason(da)]++
				rep.MissedTarget++
				continue
			case !db.Eligible:
				rep.Misses[ineligibleReason(db)]++
				rep.MissedTarget++
				continue
			case da.HRW || !db.HRW:
				rep.Misses["arm_mislabel"]++
				rep.MissedTarget++
				continue
			case da.Digest == "" || db.Digest == "" || da.Digest != db.Digest:
				rep.Misses["digest_mismatch"]++
				rep.MissedTarget++
				continue
			}
			fa, okFA := a.first[t]
			fb, okFB := b.first[t]
			ga, okGA := a.final[t]
			gb, okGB := b.final[t]
			if !okFA || !okFB || !okGA || !okGB || fa.FirstOK == nil || fb.FirstOK == nil || ga.FinalOK == nil || gb.FinalOK == nil ||
				fa.FirstMS == nil || fb.FirstMS == nil || ga.TotalMS == nil || gb.TotalMS == nil {
				rep.Misses["missing_dial_event"]++
				rep.MissedTarget++
				continue
			}
			if fa.First != da.First || fb.First != db.First {
				rep.Misses["first_mismatch"]++
				rep.MissedTarget++
				continue
			}
			if seenTarget[t] > 0 {
				rep.Misses["duplicate_target"]++
				rep.MissedTarget++
				continue
			}
			seenTarget[t]++
			rep.Pairs = append(rep.Pairs, Pair{
				Window: w,
				Target: t,
				// K is the post-filter, pre-truncation candidate count.
				K: da.N,
				A: ArmOutcome{Node: da.First, FirstOK: *fa.FirstOK, FirstMS: *fa.FirstMS, FinalOK: *ga.FinalOK, TotalMS: *ga.TotalMS},
				B: ArmOutcome{Node: db.First, FirstOK: *fb.FirstOK, FirstMS: *fb.FirstMS, FinalOK: *gb.FinalOK, TotalMS: *gb.TotalMS},
			})
		}
	}

	rep.computeMetrics()
	rep.judge()
	return rep
}

func ineligibleReason(ev Event) string {
	if ev.M <= 0 {
		if ev.N <= 10 {
			return "n<=10"
		}
		return "unknown"
	}
	return "measured_latency"
}

func (rep *Report) computeMetrics() {
	n := len(rep.Pairs)
	if n == 0 {
		return
	}
	countA := map[string]int{}
	countB := map[string]int{}
	rep.KMin = math.MaxInt
	rep.DistinctA = 0
	rep.DistinctB = 0
	var deltas []int64

	for _, p := range rep.Pairs {
		countA[p.A.Node]++
		countB[p.B.Node]++
		if p.K < rep.KMin {
			rep.KMin = p.K
		}
		if !p.A.FirstOK {
			rep.FirstFailA++
		}
		if !p.B.FirstOK {
			rep.FirstFailB++
		}
		switch {
		case p.A.FirstOK && p.B.FirstOK:
			rep.N11++
		case p.A.FirstOK && !p.B.FirstOK:
			rep.N10++
		case !p.A.FirstOK && p.B.FirstOK:
			rep.N01++
		default:
			rep.N00++
		}
		if !p.A.FinalOK {
			rep.FinalFailA++
		}
		if !p.B.FinalOK {
			rep.FinalFailB++
		}
		if p.A.FinalOK && !p.B.FinalOK {
			rep.AOkBFailFinal++
		}
		ta, tb := capMS(p.A.TotalMS), capMS(p.B.TotalMS)
		deltas = append(deltas, tb-ta)
	}
	rep.DistinctA = len(countA)
	rep.DistinctB = len(countB)
	for _, c := range countA {
		if c > rep.Top1A {
			rep.Top1A = c
		}
	}
	for _, c := range countB {
		if c > rep.Top1B {
			rep.Top1B = c
		}
	}
	sort.Slice(deltas, func(i, j int) bool { return deltas[i] < deltas[j] })
	rep.DeltaP50 = percentile(deltas, 0.50)
	rep.DeltaP90 = percentile(deltas, 0.90)
	rep.UThreshold = expectedDistinct(rep.KMin, n)
}

const observeCapMS = 10000

func capMS(ms int64) int64 {
	if ms > observeCapMS {
		return observeCapMS
	}
	if ms < 0 {
		return 0
	}
	return ms
}

func percentile(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func (rep *Report) judge() {
	n := len(rep.Pairs)
	violation := false
	add := func(format string, args ...any) { rep.Reasons = append(rep.Reasons, fmt.Sprintf(format, args...)) }

	if n > 0 {
		if rep.N10 > 2 {
			violation = true
			add("A 首拨成功而 B 首拨失败 %d 对（门槛 ≤2）", rep.N10)
		}
		if rep.FirstFailB-rep.FirstFailA > 1 {
			violation = true
			add("B 首拨失败比 A 多 %d 次（门槛 ≤1）", rep.FirstFailB-rep.FirstFailA)
		}
		if rep.AOkBFailFinal > 0 {
			violation = true
			add("A 最终成功而 B 最终失败 %d 对（门槛 0）", rep.AOkBFailFinal)
		}
		if n >= 50 && (n-rep.FinalFailA < 45 || n-rep.FinalFailB < 45) {
			violation = true
			add("最终建连成功数 A=%d B=%d（门槛各 ≥45/50）", n-rep.FinalFailA, n-rep.FinalFailB)
		}
		if rep.DeltaP50 > 50 {
			violation = true
			add("配对耗时差 P50=%dms（门槛 ≤+50ms）", rep.DeltaP50)
		}
		if rep.DeltaP90 > 200 {
			violation = true
			add("配对耗时差 P90=%dms（门槛 ≤+200ms）", rep.DeltaP90)
		}
		if rep.KMin < 11 {
			violation = true
			add("K=%d 低于 11，候选池不足以判定", rep.KMin)
		}
	}

	switch {
	case violation:
		rep.Verdict = VerdictFail
	case n < 50:
		rep.Verdict = VerdictInconclusive
		add("有效配对 %d 对，不足 50 对", n)
	case rep.Top1A < 25:
		rep.Verdict = VerdictInconclusive
		add("A 的 Top1=%d 小于 25，基线集中未充分复现", rep.Top1A)
	case rep.Top1B > 12:
		rep.Verdict = VerdictFail
		add("B 的 Top1=%d 大于 12", rep.Top1B)
		add("阈值：Top1A≥25, Top1B≤12, U_B≥%d（K=%d）", rep.UThreshold, rep.KMin)
	case rep.DistinctB < rep.UThreshold:
		rep.Verdict = VerdictFail
		add("B 的去重节点数 %d 小于阈值 %d", rep.DistinctB, rep.UThreshold)
	default:
		rep.Verdict = VerdictPass
	}
}

func anon(id string) string {
	if id == "" {
		return "-"
	}
	h := sha256.Sum256([]byte("smart-cold-ab:" + id))
	return hex.EncodeToString(h[:6])
}

// RenderMarkdown writes the anonymised report. Raw node, target and group
// names never appear.
func (rep *Report) RenderMarkdown(meta map[string]string) string {
	var b strings.Builder
	b.WriteString("# smart 冷启动 A/B 报告\n\n")
	if len(meta) > 0 {
		keys := make([]string, 0, len(meta))
		for k := range meta {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "- %s：%s\n", k, meta[k])
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "## 结论：%s\n\n", rep.Verdict)
	for _, r := range rep.Reasons {
		fmt.Fprintf(&b, "- %s\n", r)
	}
	if len(rep.Reasons) > 0 {
		b.WriteString("\n")
	}
	n := len(rep.Pairs)
	fmt.Fprintf(&b, "## 样本\n\n- 有效配对：%d（不同目标 %d）\n- 未配对目标：%d\n- 候选池 K（最小）：%d\n- B 去重节点门槛：%d\n\n", n, rep.UniqueTargets, rep.MissedTarget, rep.KMin, rep.UThreshold)

	b.WriteString("## 首拨分散度\n\n| 指标 | A（HRW 关） | B（HRW 开） |\n|---|---:|---:|\n")
	fmt.Fprintf(&b, "| Top1（最热节点被选次数） | %d | %d |\n| 去重节点数 | %d | %d |\n\n", rep.Top1A, rep.Top1B, rep.DistinctA, rep.DistinctB)

	b.WriteString("## 首拨可靠性\n\n| 四格表 | B 首拨成功 | B 首拨失败 |\n|---|---:|---:|\n")
	fmt.Fprintf(&b, "| A 首拨成功 | %d | %d |\n| A 首拨失败 | %d | %d |\n\n", rep.N11, rep.N10, rep.N01, rep.N00)
	fmt.Fprintf(&b, "- 首拨失败：A=%d B=%d（差 %d，门槛 ≤1）\n- 最终失败：A=%d B=%d（A成B败 %d 对，门槛 0）\n- 配对耗时差：P50=%dms P90=%dms（门槛 ≤+50 / ≤+200）\n\n", rep.FirstFailA, rep.FirstFailB, rep.FirstFailB-rep.FirstFailA, rep.FinalFailA, rep.FinalFailB, rep.AOkBFailFinal, rep.DeltaP50, rep.DeltaP90)

	if len(rep.Misses) > 0 {
		b.WriteString("## 未配对原因\n\n")
		keys := make([]string, 0, len(rep.Misses))
		for k := range rep.Misses {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "- %s：%d\n", k, rep.Misses[k])
		}
		b.WriteString("\n")
	}

	if n > 0 {
		b.WriteString("## 明细（已脱敏）\n\n| 窗口 | 目标 | K | A 首拨节点 | A 首拨 | A 总 | B 首拨节点 | B 首拨 | B 总 |\n|---:|---|---:|---|---:|---:|---|---:|---:|\n")
		for _, p := range rep.Pairs {
			fmt.Fprintf(&b, "| %d | %s | %d | %s | %s %dms | %dms | %s | %s %dms | %dms |\n",
				p.Window, anon(p.Target), p.K,
				anon(p.A.Node), ok(good(p.A.FirstOK)), p.A.FirstMS, p.A.TotalMS,
				anon(p.B.Node), ok(good(p.B.FirstOK)), p.B.FirstMS, p.B.TotalMS)
		}
		b.WriteString("\n")
	}
	return b.String()
}

func good(v bool) bool { return v }
func ok(v bool) string {
	if v {
		return "成功"
	}
	return "失败"
}

// SummaryJSON is the machine-readable summary (anonymised).
func (rep *Report) SummaryJSON() ([]byte, error) {
	s := map[string]any{
		"verdict":           rep.Verdict,
		"pairs":             len(rep.Pairs),
		"unique_targets":    rep.UniqueTargets,
		"k_min":             rep.KMin,
		"top1_a":            rep.Top1A,
		"top1_b":            rep.Top1B,
		"distinct_b":        rep.DistinctB,
		"u_threshold":       rep.UThreshold,
		"first_fail_a":      rep.FirstFailA,
		"first_fail_b":      rep.FirstFailB,
		"n10":               rep.N10,
		"n01":               rep.N01,
		"final_fail_a":      rep.FinalFailA,
		"final_fail_b":      rep.FinalFailB,
		"a_ok_b_fail_final": rep.AOkBFailFinal,
		"delta_p50_ms":      rep.DeltaP50,
		"delta_p90_ms":      rep.DeltaP90,
		"misses":            rep.Misses,
		"reasons":           rep.Reasons,
	}
	return json.MarshalIndent(s, "", "  ")
}
