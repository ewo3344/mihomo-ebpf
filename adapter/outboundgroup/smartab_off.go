//go:build !smartab

package outboundgroup

import "time"

// Production builds carry no experiment switch at all: the HRW ordering
// decided in R2 is always on and the recorder is a no-op, so nothing here
// costs a branch that the release binary would pay.

func smartABHRWEnabled() bool { return true }

func smartABRecording() bool { return false }

func smartABDigest(filtered []keyedProxy) string { return "" }

func smartABRecordDecision(group, scopedTarget string, isUDP bool, n, m int, eligible, applied bool, digest, first string) {
}

type smartABRun struct{}

func newSmartABRun(group, scopedTarget string, isUDP bool) *smartABRun { return nil }

func (r *smartABRun) First(node string, ok bool, took time.Duration) {}

func (r *smartABRun) Final(ok bool, took time.Duration) {}

func (r *smartABRun) elapsed() time.Duration { return 0 }
