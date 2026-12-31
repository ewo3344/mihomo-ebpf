//go:build smartab

package outboundgroup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The experiment build is the only place where the R2 rendezvous ordering can
// be switched off and where dial outcomes are written out. The switch and the
// log path both come from the environment, so a plain run of the experiment
// binary without SMART_AB_LOG behaves exactly like production.

var (
	abMu      sync.Mutex
	abFile    *os.File
	abCurPath string
)

func abWriter() *os.File {
	p := os.Getenv("SMART_AB_LOG")
	if p == "" {
		return nil
	}
	abMu.Lock()
	defer abMu.Unlock()
	if abFile != nil && abCurPath == p {
		return abFile
	}
	if abFile != nil {
		_ = abFile.Close()
		abFile = nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return nil
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND|os.O_TRUNC, 0o644)
	if err != nil {
		return nil
	}
	abFile = f
	abCurPath = p
	return f
}

func abWrite(event map[string]any) {
	f := abWriter()
	if f == nil {
		return
	}
	event["ts"] = time.Now().UnixMilli()
	line, err := json.Marshal(event)
	if err != nil {
		return
	}
	abMu.Lock()
	defer abMu.Unlock()
	_, _ = f.Write(append(line, '\n'))
}

func smartABHRWEnabled() bool {
	return os.Getenv("SMART_AB_HRW") != "0"
}

func smartABRecording() bool {
	return os.Getenv("SMART_AB_LOG") != ""
}

// smartABDigest pins the pre-ordering candidate sequence: the ordered
// provider,name pairs after the hard filters and before any ordering, so two
// arms can only be paired when they ranked the very same input.
func smartABDigest(filtered []keyedProxy) string {
	h := sha256.New()
	for _, kp := range filtered {
		h.Write([]byte(kp.proxy.ProxyInfo().ProviderName))
		h.Write([]byte{0})
		h.Write([]byte(kp.proxy.Name()))
		h.Write([]byte{1})
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func smartABRecordDecision(group, scopedTarget string, isUDP bool, n, m int, eligible, applied bool, digest, first string) {
	abWrite(map[string]any{
		"type": "decision", "group": group, "target": scopedTarget, "udp": isUDP,
		"n": n, "m": m, "eligible": eligible, "hrw": applied, "digest": digest, "first": first,
	})
}

// smartABRun follows one unpinned dial: which node took the first synchronous
// attempt, whether it connected, and how the whole dial ended.
type smartABRun struct {
	group, target string
	isUDP         bool
	start         time.Time
}

func newSmartABRun(group, scopedTarget string, isUDP bool) *smartABRun {
	return &smartABRun{group: group, target: scopedTarget, isUDP: isUDP, start: time.Now()}
}

func (r *smartABRun) First(node string, ok bool, took time.Duration) {
	abWrite(map[string]any{
		"type": "dial", "group": r.group, "target": r.target, "udp": r.isUDP,
		"first": node, "first_ok": ok, "first_ms": took.Milliseconds(),
	})
}

func (r *smartABRun) Final(ok bool, total time.Duration) {
	abWrite(map[string]any{
		"type": "final", "group": r.group, "target": r.target, "udp": r.isUDP,
		"final_ok": ok, "total_ms": total.Milliseconds(),
	})
}

func (r *smartABRun) elapsed() time.Duration { return time.Since(r.start) }
