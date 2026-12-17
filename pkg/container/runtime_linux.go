//go:build linux

package container

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
)

// Run executes Config.Command inside isolated UTS, PID, Mount, and IPC namespaces.
func Run(cfg Config, stdout, stderr io.Writer) (int, error) {
	if err := cfg.Validate(); err != nil {
		return 1, err
	}
	if cfg.Name == "" {
		cfg.Name = fmt.Sprintf("godocker-%d", os.Getpid())
	}

	cmd := exec.Command("/proc/self/exe", cfg.ChildArgs()...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUTS |
			syscall.CLONE_NEWPID |
			syscall.CLONE_NEWNS |
			syscall.CLONE_NEWIPC,
	}

	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return 1, fmt.Errorf("run container process: %w", err)
	}
	return 0, nil
}

// RunChild finishes namespace setup inside the cloned child and executes the target command.
func RunChild(args []string) int {
	cfg, err := ParseChildArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "godocker child config error: %v\n", err)
		return 1
	}

	if err := syscall.Mount("", "/", "", syscall.MS_REC|syscall.MS_PRIVATE, ""); err != nil {
		fmt.Fprintf(os.Stderr, "make root mount private failed: %v\n", err)
		return 1
	}

	if cfg.Hostname != "" {
		if err := syscall.Sethostname([]byte(cfg.Hostname)); err != nil {
			fmt.Fprintf(os.Stderr, "sethostname failed: %v\n", err)
			return 1
		}
	}

	var cg *CgroupHandle
	if cfg.Limits.MemoryMaxBytes > 0 || cfg.Limits.PidsMax > 0 || cfg.Limits.CPUQuotaUS > 0 {
		cg, err = SetupCgroupV2(cfg.Name, cfg.Limits, os.Getpid())
		if err != nil {
			fmt.Fprintf(os.Stderr, "setup cgroup failed: %v\n", err)
			return 1
		}
		defer func() { _ = cg.Cleanup() }()
	}

	if cfg.Rootfs != "" {
		if err := syscall.Chroot(cfg.Rootfs); err != nil {
			fmt.Fprintf(os.Stderr, "chroot(%s) failed: %v\n", cfg.Rootfs, err)
			return 1
		}
		if err := os.Chdir("/"); err != nil {
			fmt.Fprintf(os.Stderr, "chdir(/) failed: %v\n", err)
			return 1
		}
	}

	if cfg.MountProc || cfg.Rootfs != "" {
		if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err == nil {
			defer func() { _ = syscall.Unmount("/proc", 0) }()
		}
	}

	cmd := exec.Command(cfg.Command[0], cfg.Command[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "exec %s failed: %v\n", cfg.Command[0], err)
		return 1
	}
	return 0
}
