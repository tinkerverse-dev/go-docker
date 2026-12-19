package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tinkerverse-dev/go-docker/pkg/state"
)

func TestCLIUsageAndUnknownSubcommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run(nil, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for empty args, got %d", code)
	}
	if !strings.Contains(errBuf.String(), "usage:") {
		t.Fatalf("expected usage text, got %q", errBuf.String())
	}

	errBuf.Reset()
	if code := run([]string{"bogus"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for unknown subcommand, got %d", code)
	}
}

func TestCLIRunFlagValidation(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"run", "--memory", "invalid", "--", "/bin/true"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for bad memory flag, got %d", code)
	}
	errBuf.Reset()
	if code := run([]string{"run", "-v", "badspec", "--", "/bin/true"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for bad volume flag, got %d", code)
	}
	errBuf.Reset()
	if code := run([]string{"run", "--hostname", "ok"}, &out, &errBuf); code == 0 {
		t.Fatal("expected non-zero exit when command is missing")
	}
}

func TestCLIPSLogsAndRm(t *testing.T) {
	dir := t.TempDir()
	st := state.New(dir)
	if err := st.Save(state.Record{
		Name:      "web1",
		Hostname:  "web-box",
		Command:   []string{"/bin/sh", "-c", "echo ok"},
		Status:    "exited",
		ExitCode:  0,
		CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	logPath, err := st.LogPath("web1")
	if err != nil {
		t.Fatalf("LogPath: %v", err)
	}
	if err := os.WriteFile(logPath, []byte("booted web1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"ps", "--state-dir", dir}, &out, &errBuf); code != 0 {
		t.Fatalf("ps failed: code=%d err=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "web1") || !strings.Contains(out.String(), "web-box") {
		t.Fatalf("unexpected ps output:\n%s", out.String())
	}

	out.Reset()
	if code := run([]string{"logs", "--state-dir", dir, "web1"}, &out, &errBuf); code != 0 {
		t.Fatalf("logs failed: code=%d err=%s", code, errBuf.String())
	}
	if out.String() != "booted web1\n" {
		t.Fatalf("unexpected logs output: %q", out.String())
	}

	out.Reset()
	if code := run([]string{"rm", "--state-dir", dir, "web1"}, &out, &errBuf); code != 0 {
		t.Fatalf("rm failed: code=%d err=%s", code, errBuf.String())
	}
	if code := run([]string{"logs", "--state-dir", dir, "web1"}, &out, &errBuf); code == 0 {
		t.Fatal("expected logs to fail after rm")
	}
}
