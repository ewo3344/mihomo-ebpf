package outboundgroup

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/adapter/outbound"
	C "github.com/metacubex/mihomo/constant"
	P "github.com/metacubex/mihomo/constant/provider"

	"github.com/stretchr/testify/require"
)

// parseSmartGroup parses a smart group config the way the config loader does,
// with a single stub member. The cachefile is disabled in tests, so the group
// gets the in-memory no-op store and its Close is cheap.
func parseSmartGroup(t *testing.T, extra map[string]any) *Smart {
	t.Helper()
	proxyMap := map[string]C.Proxy{
		"COMPATIBLE": adapter.NewProxy(outbound.NewCompatible()),
		"p1":         &healthCheckCountingProxy{name: "p1"},
	}
	config := map[string]any{
		"name":    fmt.Sprintf("sticky-default-%d", capabilityTestSequence.Add(1)),
		"type":    "smart",
		"proxies": []string{"p1"},
	}
	for k, v := range extra {
		config[k] = v
	}
	group, err := ParseProxyGroup(config, proxyMap, map[string]P.ProxyProvider{}, []string{"p1"}, nil)
	require.NoError(t, err)
	s, ok := group.(*Smart)
	require.True(t, ok)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// An absent sticky key is a sticky group: the target stays where it is unless
// a clearly better node appears, and only a stuck connection is closed. An
// explicit sticky: false restores the upstream behaviour of closing the
// target's connections when it moves, and an explicit true is the default.
func TestSmartStickyDefaults(t *testing.T) {
	require.True(t, parseSmartGroup(t, nil).sticky,
		"an absent sticky must default to true")
	require.False(t, parseSmartGroup(t, map[string]any{"sticky": false}).sticky,
		"an explicit sticky: false must not be overridden by the default")
	require.True(t, parseSmartGroup(t, map[string]any{"sticky": true}).sticky,
		"an explicit sticky: true must be kept")
}

// The group JSON reports the effective value, so a dashboard can see what a
// group without the key actually does.
func TestSmartStickyDefaultShowsInJSON(t *testing.T) {
	s := parseSmartGroup(t, nil)
	raw, err := s.MarshalJSON()
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	require.Equal(t, true, payload["sticky"], "the dashboard must see the effective sticky value")
	require.Equal(t, false, mustJSONSticky(t, parseSmartGroup(t, map[string]any{"sticky": false})))
}

func mustJSONSticky(t *testing.T, s *Smart) bool {
	t.Helper()
	raw, err := s.MarshalJSON()
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(raw, &payload))
	v, ok := payload["sticky"].(bool)
	require.True(t, ok)
	return v
}
