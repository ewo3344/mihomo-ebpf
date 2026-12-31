// Command smart-cold-ab runs the cold-start A/B acceptance experiment for the
// smart group. It launches the experimental mihomo binary twice per window
// (arm A with the R2 rendezvous ordering switched off, arm B with it on),
// injects one TCP connection per target through the mixed port, pairs the two
// arms' cold-start decisions, and writes an anonymised report with the
// pre-registered verdict.
//
// Usage:
//
//	smart-cold-ab run --bin ./mihomo-smartab --config ./config.yaml \
//	    --group Smart --targets targets.txt --out ./ab-report
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type runOpts struct {
	bin      string
	snapshot string
	workDir  string
	keepWork bool
	obs      time.Duration
	ready    time.Duration
}

func main() {
	if len(os.Args) < 2 || os.Args[1] != "run" {
		usage()
		os.Exit(2)
	}
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	bin := fs.String("bin", "", "mihomo binary built with -tags smartab (required)")
	config := fs.String("config", "", "mihomo config.yaml; its directory is snapshotted for providers (required)")
	group := fs.String("group", "", "smart group name to filter events for comparison (optional)")
	targetsFile := fs.String("targets", "", "file with one host:port TCP target per line (required)")
	out := fs.String("out", "ab-report", "output directory")
	windows := fs.Int("windows", 20, "max pairing windows (20 x 5 targets = 100 attempts)")
	perWindow := fs.Int("per-window", 5, "targets per window")
	seed := fs.Int64("seed", 1, "seed for the AB/BA window order")
	ready := fs.Duration("ready", 60*time.Second, "max wait for the mixed port")
	obs := fs.Duration("observe", 10*time.Second, "per-request observation timeout")
	keepWork := fs.Bool("keep-work", false, "keep run directories for debugging")
	fs.Parse(os.Args[2:])

	if *bin == "" || *config == "" || *targetsFile == "" {
		usage()
		os.Exit(2)
	}
	targets, err := loadTargets(*targetsFile)
	if err != nil {
		fail("targets: %v", err)
	}
	need := *windows * *perWindow
	if len(targets) < need {
		fail("targets: have %d unique targets, need %d (%d windows x %d)", len(targets), need, *windows, *perWindow)
	}
	targets = targets[:need]

	if err := os.MkdirAll(*out, 0o755); err != nil {
		fail("out: %v", err)
	}
	snapshot := filepath.Join(*out, "snapshot")
	if err := copyTree(filepath.Dir(*config), snapshot); err != nil {
		fail("snapshot: %v", err)
	}

	workDir := filepath.Join(*out, "work")
	_ = os.RemoveAll(workDir)
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		fail("work: %v", err)
	}
	opts := runOpts{bin: *bin, snapshot: snapshot, workDir: workDir, keepWork: *keepWork, obs: *obs, ready: *ready}

	orders := windowOrders(*windows, *seed)
	var runs []ArmRun
	attempted := 0
	for w := 0; w < *windows; w++ {
		slice := targets[w**perWindow : (w+1)**perWindow]
		for _, arm := range orders[w] {
			evs, err := runArm(opts, arm, w, slice)
			attempted += len(slice)
			if err != nil {
				fail("window %d arm %s: %v", w, arm, err)
			}
			runs = append(runs, ArmRun{Arm: arm, Window: w, Events: filterEventsByGroup(evs, *group)})
			fmt.Printf("window %d arm %s: %d decisions, %d dials\n", w, arm, countType(evs, "decision"), countType(evs, "final"))
		}
	}
	if !*keepWork {
		_ = os.RemoveAll(workDir)
	}

	rep := BuildReport(runs)
	meta := map[string]string{
		"实验窗口": fmt.Sprintf("%d 窗 x %d 目标（共尝试 %d 次）", *windows, *perWindow, attempted),
		"A 臂":  "HRW 关（SMART_AB_HRW=0）",
		"B 臂":  "HRW 开（SMART_AB_HRW=1）",
		"生成时间": time.Now().Format("2006-01-02 15:04:05"),
		"观察上限": fmt.Sprintf("%dms", observeCapMS),
	}
	md := rep.RenderMarkdown(meta)
	if err := os.WriteFile(filepath.Join(*out, "report.md"), []byte(md), 0o644); err != nil {
		fail("report: %v", err)
	}
	sum, err := rep.SummaryJSON()
	if err != nil {
		fail("summary: %v", err)
	}
	if err := os.WriteFile(filepath.Join(*out, "summary.json"), sum, 0o644); err != nil {
		fail("summary: %v", err)
	}
	fmt.Printf("\n判定：%s（%d 有效配对）\n报告：%s/report.md\n", rep.Verdict, len(rep.Pairs), *out)
}

func countType(evs []Event, t string) int {
	n := 0
	for _, e := range evs {
		if e.Type == t {
			n++
		}
	}
	return n
}

func windowOrders(n int, seed int64) [][]string {
	orders := make([][]string, n)
	for i := range orders {
		if i%2 == 0 {
			orders[i] = []string{"A", "B"}
		} else {
			orders[i] = []string{"B", "A"}
		}
	}
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(n, func(i, j int) { orders[i], orders[j] = orders[j], orders[i] })
	return orders
}

func loadTargets(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	seen := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if _, _, err := net.SplitHostPort(line); err != nil {
			return nil, fmt.Errorf("%q: %v", line, err)
		}
		if seen[line] {
			continue
		}
		seen[line] = true
		out = append(out, line)
	}
	return out, sc.Err()
}

// armHRW maps the arm label to the experiment switch value. Arm A replays the
// pre-R2 ordering (HRW off); arm B is the shipped behaviour.
func armHRW(arm string) string {
	if arm == "A" {
		return "0"
	}
	return "1"
}

func allocPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func filterEventsByGroup(evs []Event, group string) []Event {
	if group == "" {
		return evs
	}
	out := make([]Event, 0, len(evs))
	for _, ev := range evs {
		if ev.Group == group {
			out = append(out, ev)
		}
	}
	return out
}

// patchConfig rewrites the few keys that must not collide with production or
// between arms: one fresh mixed port, no external controller, TUN/eBPF off,
// DNS listen disabled, and other inbound ports commented out. Everything else
// is left byte-for-byte so the health-check and provider behaviour stay exactly
// as configured.
func patchConfig(text string, mixedPort int) (string, error) {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines)+2)
	section := ""
	sawMixed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		if section != "" {
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				out = append(out, line)
				continue
			}
			if indent > 0 {
				switch section {
				case "tun", "ebpf":
					if strings.HasPrefix(trimmed, "enable:") {
						out = append(out, line[:indent]+"enable: false")
						continue
					}
				case "dns":
					if strings.HasPrefix(trimmed, "listen:") {
						out = append(out, line[:indent]+"# [smart-cold-ab] disabled: "+trimmed)
						continue
					}
				}
				out = append(out, line)
				continue
			}
			section = ""
		}
		if indent == 0 && trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			key, _, hasColon := strings.Cut(trimmed, ":")
			if hasColon {
				switch strings.TrimSpace(key) {
				case "tun":
					section = "tun"
				case "ebpf":
					section = "ebpf"
				case "dns":
					section = "dns"
				case "listeners", "tproxy-port", "redir-port":
					return "", fmt.Errorf("config uses %q which smart-cold-ab does not support; use a plain inbound config for the experiment", strings.TrimSpace(key))
				case "mixed-port":
					out = append(out, fmt.Sprintf("mixed-port: %d", mixedPort))
					sawMixed = true
					continue
				case "port", "socks-port", "external-controller", "external-controller-tls", "external-controller-unix", "external-controller-pipe":
					out = append(out, "# [smart-cold-ab] disabled: "+trimmed)
					continue
				}
			}
		}
		out = append(out, line)
	}
	if !sawMixed {
		out = append(out, fmt.Sprintf("mixed-port: %d", mixedPort))
	}
	return strings.Join(out, "\n"), nil
}

// copyTree snapshots the config directory (providers included) while skipping
// volatile state, runtime sockets, large binaries and backups. A fresh run
// directory therefore starts with the frozen provider snapshot and no learned
// history — the cold state the experiment requires.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o755)
		}
		name := d.Name()
		if d.IsDir() {
			switch name {
			case ".git", "run", "backup", "dashboard":
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		switch name {
		case "mihomo", "mihomo.prev":
			return nil
		}
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".db") || strings.HasSuffix(lower, ".log") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
}

// runArm launches one arm for one window and returns its events. The process
// is stopped (SIGTERM, then SIGKILL) and its run directory removed afterwards,
// so a completed or aborted experiment leaves nothing running behind.
func runArm(opts runOpts, arm string, window int, targets []string) ([]Event, error) {
	rdir := filepath.Join(opts.workDir, fmt.Sprintf("w%02d-%s", window, arm))
	_ = os.RemoveAll(rdir)
	if err := os.MkdirAll(rdir, 0o755); err != nil {
		return nil, err
	}
	defer func() {
		if !opts.keepWork {
			_ = os.RemoveAll(rdir)
		}
	}()
	if err := copyTree(opts.snapshot, rdir); err != nil {
		return nil, fmt.Errorf("copy snapshot: %v", err)
	}
	cfgPath := filepath.Join(rdir, "config.yaml")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return nil, fmt.Errorf("read config: %v", err)
	}
	port, err := allocPort()
	if err != nil {
		return nil, err
	}
	patched, err := patchConfig(string(raw), port)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(cfgPath, []byte(patched), 0o600); err != nil {
		return nil, err
	}
	logPath := filepath.Join(rdir, "ab.jsonl")

	cmd := exec.Command(opts.bin, "-d", rdir, "-f", cfgPath)
	cmd.Env = append(os.Environ(), "SMART_AB_LOG="+logPath, "SMART_AB_HRW="+armHRW(arm))
	ml, err := os.Create(filepath.Join(rdir, "mihomo.log"))
	if err != nil {
		return nil, err
	}
	defer ml.Close()
	cmd.Stdout = ml
	cmd.Stderr = ml
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
	}

	// Wait until the mixed port answers, or the process dies.
	deadline := time.Now().Add(opts.ready)
	for {
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 500*time.Millisecond)
		if err == nil {
			c.Close()
			break
		}
		select {
		case e := <-done:
			return nil, fmt.Errorf("mihomo exited before ready: %v", e)
		default:
		}
		if time.Now().After(deadline) {
			stop()
			return nil, fmt.Errorf("mixed port %d not ready within %s", port, opts.ready)
		}
		time.Sleep(200 * time.Millisecond)
	}

	for _, t := range targets {
		_ = injectRequest(port, t, opts.obs)
	}
	stop()

	f, err := os.Open(logPath)
	if err != nil {
		return nil, fmt.Errorf("read events: %v", err)
	}
	defer f.Close()
	var evs []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err == nil && ev.Type != "" {
			evs = append(evs, ev)
		}
	}
	return evs, sc.Err()
}

// injectRequest drives one TCP CONNECT through the mixed port. The official
// first-dial and total metrics come from the mihomo-side JSONL; this only
// generates the traffic.
func injectRequest(port int, target string, timeout time.Duration) error {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return err
	}
	buf := make([]byte, 512)
	// The response may be a proxy success or a failure; both are real dial
	// outcomes recorded by the instrumented binary.
	_, _ = conn.Read(buf)
	return nil
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: smart-cold-ab run --bin <mihomo-smartab> --config <config.yaml> --targets <file> [--out ./ab-report] [--windows 20] [--per-window 5]")
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "smart-cold-ab: "+format+"\n", args...)
	os.Exit(1)
}
