package adapter

import (
	"reflect"
	"testing"

	"github.com/metacubex/mihomo/adapter/outbound"
	C "github.com/metacubex/mihomo/constant"
)

func unwrapProxyAdapter(a C.ProxyAdapter) C.ProxyAdapter {
	for {
		v := reflect.ValueOf(a)
		if v.Kind() == reflect.Ptr && !v.IsNil() {
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return a
		}
		field := v.FieldByName("ProxyAdapter")
		if !field.IsValid() || !field.CanInterface() {
			return a
		}
		next, ok := field.Interface().(C.ProxyAdapter)
		if !ok || next == a {
			return a
		}
		a = next
	}
}

func TestParseOppaProxy(t *testing.T) {
	proxy, err := ParseProxy(map[string]any{
		"type":     "oppa",
		"name":     "test-oppa",
		"server":   "example.com",
		"port":     443,
		"password": "secret",
	})
	if err != nil {
		t.Fatalf("ParseProxy returned error: %v", err)
	}
	if proxy.Type() != C.Oppa {
		t.Fatalf("unexpected proxy type: %v", proxy.Type())
	}
	if _, ok := unwrapProxyAdapter(proxy.Adapter()).(*outbound.Oppa); !ok {
		t.Fatalf("expected *outbound.Oppa, got %T", unwrapProxyAdapter(proxy.Adapter()))
	}
}
