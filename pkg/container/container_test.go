package container

import (
	"os"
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
		MountProc: true,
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
	if parsed.Hostname != orig.Hostname || parsed.Name != orig.Name {
		t.Fatalf("identity mismatch: got %+v", parsed)
	}
	if parsed.Limits.MemoryMaxBytes != orig.Limits.MemoryMaxBytes || parsed.Limits.PidsMax != 32 {
		t.Fatalf("limits mismatch: got %+v", parsed.Limits)
	}
	if !parsed.MountProc || len(parsed.Command) != 3 {
		t.Fatalf("command/mount mismatch: got %+v", parsed)
	}
}

func TestConfigValidationRejectsBadInput(t *testing.T) {
	if err := (Config{Command: nil}).Validate(); err == nil {
		t.Fatal("expected empty command validation error")
	}
	if err := (Config{Name: "../escape", Command: []string{"/bin/true"}}).Validate(); err == nil {
		t.Fatal("expected path traversal rejection in container name")
	}
}
