package container

import (
	"bytes"
	"errors"
	"os"
	"runtime"
	"testing"
)

// TestMain lets a compiled go test binary act as its own `/proc/self/exe child` re-exec target.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "child" {
		os.Exit(RunChild(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func TestConfigEncodeAndParseRoundTrip(t *testing.T) {
	orig := Config{
		Name:      "box1",
		Hostname:  "tinkerbox",
		Rootfs:    "",
		WorkDir:   "/work",
		MountProc: true,
		Env:       []string{"APP=demo", "MODE=strict"},
		Mounts: []VolumeMount{
			{HostPath: "/tmp/src", ContainerPath: "/mnt/data", ReadOnly: false},
			{HostPath: "/tmp/cfg", ContainerPath: "/etc/app", ReadOnly: true},
		},
		Limits: CgroupLimits{
			MemoryMaxBytes: 64 * 1024 * 1024,
			PidsMax:        32,
			CPUQuotaUS:     50000,
			CPUPeriodUS:    100000,
		},
		Command: []string{"/bin/sh", "-c", "hostname"},
	}

	args := orig.ChildArgs()
	parsed, err := ParseChildArgs(args[1:])
	if err != nil {
		t.Fatalf("ParseChildArgs failed: %v", err)
	}
	if parsed.Hostname != orig.Hostname || parsed.Name != orig.Name || parsed.WorkDir != orig.WorkDir {
		t.Fatalf("identity mismatch: got %+v", parsed)
	}
	if parsed.Limits != orig.Limits {
		t.Fatalf("limits mismatch: got %+v want %+v", parsed.Limits, orig.Limits)
	}
	if !parsed.MountProc || len(parsed.Command) != 3 || len(parsed.Env) != 2 || len(parsed.Mounts) != 2 {
		t.Fatalf("fields mismatch: got %+v", parsed)
	}
	if !parsed.Mounts[1].ReadOnly || parsed.Mounts[1].ContainerPath != "/etc/app" {
		t.Fatalf("readonly mount mismatch: %+v", parsed.Mounts[1])
	}
}

func TestParseChildArgsRejectsMalformedFlags(t *testing.T) {
	badCases := [][]string{
		{"--mem=notanumber", "--", "/bin/true"},
		{"--pids=abc", "--", "/bin/true"},
		{"--cpu-quota=xyz", "--", "/bin/true"},
		{"--cpu-period=xyz", "--", "/bin/true"},
		{"--unknown-flag", "--", "/bin/true"},
		{"--mount", "relative:notabs", "--", "/bin/true"},
		{"--", ""},
	}
	for _, args := range badCases {
		if _, err := ParseChildArgs(args); err == nil {
			t.Fatalf("expected ParseChildArgs(%v) to fail", args)
		}
	}
}

func TestConfigValidationRejectsBadInput(t *testing.T) {
	badConfigs := []Config{
		{Command: nil},
		{Command: []string{"   "}},
		{Name: "../escape", Command: []string{"/bin/true"}},
		{Name: "a/b", Command: []string{"/bin/true"}},
		{Name: ".", Command: []string{"/bin/true"}},
		{Name: "bad name", Command: []string{"/bin/true"}},
		{Hostname: "bad host", Command: []string{"/bin/true"}},
		{Rootfs: "/a", RootfsTar: "/b.tar", Command: []string{"/bin/true"}},
		{WorkDir: "relative/dir", Command: []string{"/bin/true"}},
		{Limits: CgroupLimits{MemoryMaxBytes: -1}, Command: []string{"/bin/true"}},
		{Limits: CgroupLimits{PidsMax: -2}, Command: []string{"/bin/true"}},
		{Limits: CgroupLimits{CPUQuotaUS: -5}, Command: []string{"/bin/true"}},
		{Env: []string{"NOEQUALS"}, Command: []string{"/bin/true"}},
		{Env: []string{"=VALUE"}, Command: []string{"/bin/true"}},
		{Mounts: []VolumeMount{{HostPath: "/tmp", ContainerPath: "rel"}}, Command: []string{"/bin/true"}},
		{Mounts: []VolumeMount{{HostPath: "/tmp", ContainerPath: "/mnt/../escape"}}, Command: []string{"/bin/true"}},
	}
	for i, cfg := range badConfigs {
		if err := cfg.Validate(); err == nil {
			t.Fatalf("case %d: expected validation failure for %+v", i, cfg)
		}
	}
}

func TestParseVolumeMount(t *testing.T) {
	m, err := ParseVolumeMount("/host/dir:/guest/dir:ro")
	if err != nil || !m.ReadOnly || m.HostPath != "/host/dir" || m.ContainerPath != "/guest/dir" {
		t.Fatalf("unexpected ro mount: %+v (err=%v)", m, err)
	}
	m2, err := ParseVolumeMount("/host/dir:/guest/dir:rw")
	if err != nil || m2.ReadOnly {
		t.Fatalf("unexpected rw mount: %+v (err=%v)", m2, err)
	}
	if m.String() != "/host/dir:/guest/dir:ro" || m2.String() != "/host/dir:/guest/dir" {
		t.Fatalf("unexpected String(): %q / %q", m.String(), m2.String())
	}
	for _, bad := range []string{"", "onlyone", "/a:/b:bad", "/a:/b:ro:extra", ":/b", "/a:rel", "/a:/b/../c"} {
		if _, err := ParseVolumeMount(bad); err == nil {
			t.Fatalf("expected ParseVolumeMount(%q) error", bad)
		}
	}
}

func TestParseByteSize(t *testing.T) {
	cases := map[string]int64{
		"":     0,
		"0":    0,
		"512":  512,
		"128b": 128,
		"4k":   4 * 1024,
		"4KB":  4 * 1024,
		"64m":  64 * 1024 * 1024,
		"64MB": 64 * 1024 * 1024,
		"1g":   1024 * 1024 * 1024,
		"2GB":  2 * 1024 * 1024 * 1024,
	}
	for in, want := range cases {
		got, err := ParseByteSize(in)
		if err != nil || got != want {
			t.Fatalf("ParseByteSize(%q) = (%d, %v), want (%d, nil)", in, got, err, want)
		}
	}
	for _, bad := range []string{"-1", "-64m", "m", "abc", "10x", "999999999999g"} {
		if _, err := ParseByteSize(bad); err == nil {
			t.Fatalf("expected ParseByteSize(%q) to fail", bad)
		}
	}
}

func TestNonLinuxStubReturnsErrLinuxRequired(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("stub behavior applies only to non-Linux platforms")
	}
	var out, errBuf bytes.Buffer
	code, err := Run(Config{Hostname: "box", Command: []string{"/bin/true"}}, &out, &errBuf)
	if code == 0 || !errors.Is(err, ErrLinuxRequired) {
		t.Fatalf("expected ErrLinuxRequired, got code=%d err=%v", code, err)
	}
	if RunChild([]string{"--", "/bin/true"}) == 0 {
		t.Fatal("expected non-zero RunChild on non-Linux")
	}
}
