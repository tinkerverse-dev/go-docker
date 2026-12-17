//go:build linux

package container

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestLinuxNamespaceIsolation(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("skipping live Linux namespace test without root/CAP_SYS_ADMIN")
	}

	var out, errBuf bytes.Buffer
	cfg := Config{
		Name:      "tinker-ns-test",
		Hostname:  "isolated-host",
		MountProc: true,
		Limits: CgroupLimits{
			MemoryMaxBytes: 64 * 1024 * 1024,
			PidsMax:        32,
		},
		Command: []string{"/bin/sh", "-c", "echo host=$(hostname) pid=$$"},
	}

	code, err := Run(cfg, &out, &errBuf)
	if err != nil {
		t.Fatalf("Run returned error: %v (stderr=%s)", err, errBuf.String())
	}
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr=%s)", code, errBuf.String())
	}
	got := strings.TrimSpace(out.String())
	if !strings.Contains(got, "host=isolated-host") {
		t.Fatalf("expected isolated UTS hostname, got %q", got)
	}
}

func TestLinuxExitCodePropagation(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("skipping live Linux namespace test without root/CAP_SYS_ADMIN")
	}
	var out, errBuf bytes.Buffer
	cfg := Config{
		Hostname: "exit-test",
		Command:  []string{"/bin/sh", "-c", "exit 42"},
	}
	code, err := Run(cfg, &out, &errBuf)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if code != 42 {
		t.Fatalf("expected exit code 42, got %d", code)
	}
}
