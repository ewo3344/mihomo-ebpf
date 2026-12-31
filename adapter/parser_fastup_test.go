package adapter

import (
	"testing"

	C "github.com/metacubex/mihomo/constant"
)

func TestParseFastupTrojanProxyWithMpwAndSmux(t *testing.T) {
	proxy, err := ParseProxy(map[string]any{
		"name":             "fastup-explicit",
		"type":             "trojan",
		"server":           "example.com",
		"port":             443,
		"password":         "synthetic-password",
		"mpw":              "nya20241209",
		"sni":              "example.com",
		"skip-cert-verify": true,
		"udp":              true,
		"smux": map[string]any{
			"enabled":  true,
			"protocol": "h2mux",
		},
	})
	if err != nil {
		t.Fatalf("ParseProxy failed: %v", err)
	}
	defer func() { _ = proxy.Close() }()
	if proxy.Type() != C.Trojan {
		t.Fatalf("got type %v, want %v", proxy.Type(), C.Trojan)
	}
}

func TestParseFastupTrojanProxyWithSuffixAutoMux(t *testing.T) {
	proxy, err := ParseProxy(map[string]any{
		"name":             "fastup-suffix",
		"type":             "trojan",
		"server":           "example.com",
		"port":             443,
		"password":         "synthetic-password#fastup",
		"sni":              "example.com",
		"skip-cert-verify": true,
	})
	if err != nil {
		t.Fatalf("ParseProxy failed: %v", err)
	}
	defer func() { _ = proxy.Close() }()
	if proxy.Type() != C.Trojan {
		t.Fatalf("got type %v, want %v", proxy.Type(), C.Trojan)
	}
}
