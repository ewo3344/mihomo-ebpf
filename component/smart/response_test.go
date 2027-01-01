package smart

import (
	"testing"
	"time"

	"github.com/metacubex/http"
)

func TestClassifyResponseChallengeFingerprints(t *testing.T) {
	now := time.Now()

	cases := []struct {
		name   string
		status int
		header http.Header
		body   []byte
	}{
		{
			name:   "google sorry redirect",
			status: http.StatusFound,
			header: http.Header{"Location": {"https://www.google.com/sorry/index?continue=https://www.google.com/"}},
		},
		{
			name:   "google sorry body",
			status: http.StatusOK,
			header: http.Header{},
			body:   []byte("Our systems have detected unusual traffic from your computer network."),
		},
		{
			name:   "cloudflare challenge body with cf-ray",
			status: http.StatusOK,
			header: http.Header{"Cf-Ray": {"abc123-HKG"}},
			body:   []byte("<html><title>Just a moment...</title><script src=\"/cdn-cgi/challenge-platform/h/g\"></script></html>"),
		},
	}

	for _, tc := range cases {
		v := ClassifyResponse(tc.status, tc.header, tc.body, now)
		if v.Action != VerdictRecord || v.Reason != ReasonChallenge {
			t.Errorf("%s: got (%v, %q), want (VerdictRecord, %q)", tc.name, v.Action, v.Reason, ReasonChallenge)
		}
	}

	// Non-CF normal body with "just a moment..." must not false-positive.
	v := ClassifyResponse(http.StatusOK, http.Header{}, []byte("Just a moment... loading app"), now)
	if v.Action != VerdictReachable {
		t.Errorf("non-cf body should be reachable, got (%v, %q)", v.Action, v.Reason)
	}
}
