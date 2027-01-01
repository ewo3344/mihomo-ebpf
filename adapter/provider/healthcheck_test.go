package provider

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/metacubex/mihomo/common/singledo"
	"github.com/metacubex/mihomo/common/utils"
	C "github.com/metacubex/mihomo/constant"
)

type backoffTestProxy struct {
	C.Proxy
	name  string
	alive atomic.Bool
	calls atomic.Int32
}

func (p *backoffTestProxy) Name() string                      { return p.name }
func (p *backoffTestProxy) AliveForTestUrl(string) bool       { return p.alive.Load() }
func (p *backoffTestProxy) LastDelayForTestUrl(string) uint16 { return 100 }
func (p *backoffTestProxy) URLTest(context.Context, string, utils.IntRanges[uint16]) (uint16, error) {
	p.calls.Add(1)
	return 0, nil
}

func TestHealthCheckAutomaticBackoffAndManualCheck(t *testing.T) {
	dead := &backoffTestProxy{name: "dead-node"}
	dead.alive.Store(false)
	live := &backoffTestProxy{name: "live-node"}
	live.alive.Store(true)

	hc := NewHealthCheck([]C.Proxy{dead, live}, "https://cp.cloudflare.com", 1000, 300, false, nil)
	hc.singleDo = singledo.NewSingle[struct{}](0)
	defer hc.close()

	// 3 consecutive failures trigger backoff (skip 1 round).
	hc.checkAutomatic()
	hc.checkAutomatic()
	hc.checkAutomatic()
	if got := dead.calls.Load(); got != 3 {
		t.Fatalf("expected 3 initial dead probes, got %d", got)
	}
	if got := live.calls.Load(); got != 3 {
		t.Fatalf("expected 3 live probes, got %d", got)
	}

	// Next automatic round skips dead-node, probes live-node.
	hc.checkAutomatic()
	if got := dead.calls.Load(); got != 3 {
		t.Fatalf("expected dead-node to be skipped on backoff round, got %d calls", got)
	}
	if got := live.calls.Load(); got != 4 {
		t.Fatalf("expected live-node to be probed every round, got %d calls", got)
	}

	// Manual check always probes dead-node despite backoff.
	hc.check()
	if got := dead.calls.Load(); got != 4 {
		t.Fatalf("expected manual check to probe dead-node, got %d calls", got)
	}

	// Recovery clears backoff.
	dead.alive.Store(true)
	hc.checkAutomatic()
	hc.checkAutomatic()
	if got := dead.calls.Load(); got != 6 {
		t.Fatalf("expected recovered node to be probed normally, got %d calls", got)
	}
}
