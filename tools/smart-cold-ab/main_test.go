package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestPatchConfigIsolatesProductionSettings(t *testing.T) {
	input := strings.Join([]string{
		"mixed-port: 7890",
		"port: 7891",
		"socks-port: 7892",
		"external-controller: 127.0.0.1:9090",
		"external-controller-unix: /var/lib/mihomo/run/controller.sock",
		"external-controller-pipe: \\\\.\\pipe\\mihomo",
		"dns:",
		"  enable: true",
		"  listen: 0.0.0.0:1053",
		"ebpf:",
		"  enable: true",
		"  mode: cgroup",
		"tun:",
		"  enable: true",
		"  stack: mixed",
	}, "\n")

	got, err := patchConfig(input, 12345)
	if err != nil {
		t.Fatalf("patchConfig failed: %v", err)
	}
	for _, want := range []string{
		"mixed-port: 12345",
		"# [smart-cold-ab] disabled: port: 7891",
		"# [smart-cold-ab] disabled: socks-port: 7892",
		"# [smart-cold-ab] disabled: external-controller: 127.0.0.1:9090",
		"# [smart-cold-ab] disabled: external-controller-unix: /var/lib/mihomo/run/controller.sock",
		"# [smart-cold-ab] disabled: external-controller-pipe: \\\\.\\pipe\\mihomo",
		"  # [smart-cold-ab] disabled: listen: 0.0.0.0:1053",
		"  enable: false",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("patched config missing %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "  enable: false") != 2 {
		t.Errorf("expected both ebpf and tun enable: false, got:\n%s", got)
	}
}

func TestCopyTreeSkipsNonRegularBinariesAndRuntimeDirs(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "snap")

	mustWrite := func(rel, content string) {
		p := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mustWrite("config.yaml", "mixed-port: 7890\n")
	mustWrite("proxy_provider/p1.yaml", "proxies: []\n")
	mustWrite("cache.db", "volatile")
	mustWrite("mihomo.log", "log")
	mustWrite("mihomo", "binary")
	mustWrite("mihomo.prev", "old-binary")
	mustWrite("run/config.yaml", "runtime")
	mustWrite("backup/old.yaml", "backup")
	mustWrite("dashboard/index.html", "ui")
	mustWrite(".git/HEAD", "ref")

	fifo := filepath.Join(src, "controller.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := copyTree(src, dst); err != nil {
		t.Fatalf("copyTree failed: %v", err)
	}

	for _, keep := range []string{"config.yaml", "proxy_provider/p1.yaml"} {
		if _, err := os.Stat(filepath.Join(dst, keep)); err != nil {
			t.Errorf("expected %s to be copied: %v", keep, err)
		}
	}
	for _, skip := range []string{"cache.db", "mihomo.log", "mihomo", "mihomo.prev", "run", "backup", "dashboard", ".git", "controller.fifo"} {
		if _, err := os.Stat(filepath.Join(dst, skip)); !os.IsNotExist(err) {
			t.Errorf("expected %s to be skipped, got err=%v", skip, err)
		}
	}
}

func TestFilterEventsByGroup(t *testing.T) {
	evs := []Event{
		{Type: "decision", Group: "全部节点"},
		{Type: "decision", Group: "香港"},
		{Type: "final", Group: "全部节点"},
	}
	if got := filterEventsByGroup(evs, ""); len(got) != 3 {
		t.Fatalf("empty group should keep all events, got %d", len(got))
	}
	got := filterEventsByGroup(evs, "香港")
	if len(got) != 1 || got[0].Group != "香港" {
		t.Fatalf("expected only 香港 event, got %+v", got)
	}
}
