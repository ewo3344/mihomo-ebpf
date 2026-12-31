//go:build smartab

package outboundgroup

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// readABEvents parses the experiment JSONL exactly the way the acceptance
// tool does, so the P0 tests exercise the real contract.
type abEvent struct {
	Type     string `json:"type"`
	Target   string `json:"target"`
	N        int    `json:"n"`
	M        int    `json:"m"`
	Eligible bool   `json:"eligible"`
	HRW      bool   `json:"hrw"`
	Digest   string `json:"digest"`
	First    string `json:"first"`
}

func readABEvents(t *testing.T, path string) []abEvent {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	var evs []abEvent
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var ev abEvent
		if err := json.Unmarshal(sc.Bytes(), &ev); err == nil && ev.Type != "" {
			evs = append(evs, ev)
		}
	}
	return evs
}
