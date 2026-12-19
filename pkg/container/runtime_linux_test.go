//go:build linux

package container

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tinkerverse-dev/go-docker/pkg/state"
)

func TestLinuxNamespaceIsolationAndCgroupCleanup(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("skipping live Linux namespace test without root/CAP_SYS_ADMIN")
	}

	stateDir := t.TempDir()
	var out, errBuf bytes.Buffer
	cfg := Config{
		Name:      "tinker-ns-test",
		Hostname:  "isolated-host",
		MountProc: true,
		StateDir:  stateDir,
		Env:       []string{"CONTAINER_TAG=live"},
		WorkDir:   "/tmp",
		Limits: CgroupLimits{
			MemoryMaxBytes: 64 * 1024 * 1024,
			PidsMax:        32,
			CPUQuotaUS:     50000,
			CPUPeriodUS:    100000,
		},
		Command: []string{"/bin/sh", "-c", "echo host=$(hostname) pid=$$ pwd=$(pwd) tag=$CONTAINER_TAG"},
	}

	code, err := Run(cfg, &out, &errBuf)
	if err != nil {
		t.Fatalf("Run returned error: %v (stderr=%s)", err, errBuf.String())
	}
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d (stderr=%s)", code, errBuf.String())
	}
	got := strings.TrimSpace(out.String())
	if !strings.Contains(got, "host=isolated-host") || !strings.Contains(got, "tag=live") || !strings.Contains(got, "pwd=/tmp") {
		t.Fatalf("unexpected container output: %q", got)
	}

	if _, err := os.Stat(filepath.Join(defaultCgroupRoot, cfg.Name)); !os.IsNotExist(err) {
		t.Fatalf("expected cgroup %s to be cleaned up after exit", cfg.Name)
	}

	st := state.New(stateDir)
	rec, err := st.Load(cfg.Name)
	if err != nil {
		t.Fatalf("state.Load: %v", err)
	}
	if rec.Status != "exited" || rec.ExitCode != 0 {
		t.Fatalf("unexpected container state: %+v", rec)
	}
	logs, err := st.ReadLogs(cfg.Name)
	if err != nil || !strings.Contains(logs, "host=isolated-host") {
		t.Fatalf("unexpected captured logs: %q (err=%v)", logs, err)
	}
}

func TestLinuxBindMountReadWriteAndReadOnly(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("skipping live Linux bind-mount test without root/CAP_SYS_ADMIN")
	}

	hostRW := t.TempDir()
	hostRO := t.TempDir()
	if err := os.WriteFile(filepath.Join(hostRO, "seed.txt"), []byte("immutable-data"), 0o644); err != nil {
		t.Fatalf("write seed: %v", err)
	}

	targetRW := filepath.Join(t.TempDir(), "mnt-rw")
	targetRO := filepath.Join(t.TempDir(), "mnt-ro")

	var out, errBuf bytes.Buffer
	cfg := Config{
		Name:     "tinker-vol-test",
		Hostname: "vol-host",
		Mounts: []VolumeMount{
			{HostPath: hostRW, ContainerPath: targetRW, ReadOnly: false},
			{HostPath: hostRO, ContainerPath: targetRO, ReadOnly: true},
		},
		Command: []string{
			"/bin/sh", "-c",
			"cat " + targetRO + "/seed.txt && echo written > " + targetRW + "/out.txt && (echo fail > " + targetRO + "/nope.txt 2>/dev/null && exit 9 || exit 0)",
		},
	}

	code, err := Run(cfg, &out, &errBuf)
	if err != nil || code != 0 {
		t.Fatalf("bind mount run failed: code=%d err=%v stdout=%q stderr=%q", code, err, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "immutable-data") {
		t.Fatalf("expected seed content in stdout, got %q", out.String())
	}
	written, err := os.ReadFile(filepath.Join(hostRW, "out.txt"))
	if err != nil || strings.TrimSpace(string(written)) != "written" {
		t.Fatalf("expected rw bind mount write visible on host, got %q (err=%v)", string(written), err)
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

func TestLinuxBindMountRejectsSymlinkEscapeInRootfs(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("skipping live Linux bind-mount test without root/CAP_SYS_ADMIN")
	}
	rootDir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(rootDir, "escape")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	hostVol := t.TempDir()

	if _, err := resolveContainedMountTarget(rootDir, "/escape/mnt"); err == nil {
		t.Fatal("expected symlink escaping rootfs to be rejected")
	}

	var out, errBuf bytes.Buffer
	cfg := Config{
		Hostname: "escape-check",
		Rootfs:   rootDir,
		Mounts:   []VolumeMount{{HostPath: hostVol, ContainerPath: "/escape/mnt", ReadOnly: true}},
		Command:  []string{"/bin/true"},
	}
	code, _ := Run(cfg, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected container launch to fail when mount target escapes rootfs")
	}
	if _, err := os.Stat(filepath.Join(outside, "mnt")); !os.IsNotExist(err) {
		t.Fatal("bind mount created directory outside rootfs via symlink")
	}
}
