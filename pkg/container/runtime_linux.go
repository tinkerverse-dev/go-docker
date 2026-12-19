//go:build linux

package container

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/tinkerverse-dev/go-docker/pkg/rootfs"
	"github.com/tinkerverse-dev/go-docker/pkg/state"
)

// Run executes Config.Command inside isolated UTS, PID, Mount, and IPC namespaces.
// When cgroups v2 limits are configured, the parent synchronizes with the child over
// an inherited pipe (FD 3), attaches the child's host-namespace PID to the cgroup,
// releases the child to exec, and cleans up the cgroup directory after exit.
func Run(cfg Config, stdout, stderr io.Writer) (int, error) {
	if err := cfg.Validate(); err != nil {
		return 1, err
	}
	if cfg.Name == "" {
		cfg.Name = fmt.Sprintf("godocker-%d-%d", os.Getpid(), time.Now().UnixNano()%100000)
	}

	if cfg.RootfsTar != "" {
		tmpRoot, err := os.MkdirTemp("", "godocker-rootfs-*")
		if err != nil {
			return 1, fmt.Errorf("create temp rootfs: %w", err)
		}
		defer os.RemoveAll(tmpRoot)
		if err := rootfs.ExtractTar(cfg.RootfsTar, tmpRoot); err != nil {
			return 1, fmt.Errorf("extract rootfs tar: %w", err)
		}
		cfg.Rootfs = tmpRoot
	}

	var st *state.Store
	var rec state.Record
	var logFile *os.File
	cmdStdout := stdout
	cmdStderr := stderr

	if cfg.StateDir != "" {
		st = state.New(cfg.StateDir)
		logPath, err := st.LogPath(cfg.Name)
		if err != nil {
			return 1, fmt.Errorf("prepare container state: %w", err)
		}
		logFile, err = os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return 1, fmt.Errorf("open container log: %w", err)
		}
		defer logFile.Close()

		if stdout != nil {
			cmdStdout = io.MultiWriter(stdout, logFile)
		} else {
			cmdStdout = logFile
		}
		if stderr != nil {
			cmdStderr = io.MultiWriter(stderr, logFile)
		} else {
			cmdStderr = logFile
		}

		mounts := make([]string, len(cfg.Mounts))
		for i, m := range cfg.Mounts {
			mounts[i] = m.String()
		}
		rec = state.Record{
			Name:      cfg.Name,
			Hostname:  cfg.Hostname,
			Command:   append([]string(nil), cfg.Command...),
			Status:    "running",
			Rootfs:    cfg.Rootfs,
			Mounts:    mounts,
			CreatedAt: time.Now().UTC(),
		}
		if err := st.Save(rec); err != nil {
			return 1, fmt.Errorf("save container state: %w", err)
		}
	}

	hasCgroup := cfg.Limits.MemoryMaxBytes > 0 || cfg.Limits.PidsMax > 0 || cfg.Limits.CPUQuotaUS > 0
	var syncR, syncW *os.File
	if hasCgroup {
		var err error
		syncR, syncW, err = os.Pipe()
		if err != nil {
			return 1, fmt.Errorf("create cgroup sync pipe: %w", err)
		}
		cfg.SyncFD = 3
	}

	cmd := exec.Command("/proc/self/exe", cfg.ChildArgs()...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = cmdStdout
	cmd.Stderr = cmdStderr
	if syncR != nil {
		cmd.ExtraFiles = []*os.File{syncR}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags: syscall.CLONE_NEWUTS |
			syscall.CLONE_NEWPID |
			syscall.CLONE_NEWNS |
			syscall.CLONE_NEWIPC,
	}

	if err := cmd.Start(); err != nil {
		if syncR != nil {
			_ = syncR.Close()
			_ = syncW.Close()
		}
		if st != nil {
			rec.Status = "exited"
			rec.ExitCode = 1
			rec.FinishedAt = time.Now().UTC()
			_ = st.Save(rec)
		}
		return 1, fmt.Errorf("start container process: %w", err)
	}
	if syncR != nil {
		_ = syncR.Close()
	}

	if st != nil && cmd.Process != nil {
		rec.PID = cmd.Process.Pid
		_ = st.Save(rec)
	}

	if hasCgroup {
		cg, cgErr := SetupCgroupV2(cfg.Name, cfg.Limits, cmd.Process.Pid)
		if cgErr != nil {
			_, _ = syncW.Write([]byte("E"))
			_ = syncW.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			if st != nil {
				rec.Status = "exited"
				rec.ExitCode = 1
				rec.FinishedAt = time.Now().UTC()
				_ = st.Save(rec)
			}
			return 1, fmt.Errorf("setup cgroup failed: %w", cgErr)
		}
		defer func() { _ = cg.Cleanup() }()
		_, _ = syncW.Write([]byte("G"))
		_ = syncW.Close()
	}

	waitErr := cmd.Wait()
	exitCode := 0
	var retErr error
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = 1
			retErr = fmt.Errorf("wait container process: %w", waitErr)
		}
	}

	if st != nil {
		rec.Status = "exited"
		rec.ExitCode = exitCode
		rec.FinishedAt = time.Now().UTC()
		_ = st.Save(rec)
	}
	return exitCode, retErr
}

func resolveContainedMountTarget(rootfsDir, containerPath string) (string, error) {
	realRoot, err := filepath.EvalSymlinks(rootfsDir)
	if err != nil {
		return "", fmt.Errorf("resolve rootfs %s: %w", rootfsDir, err)
	}
	relPath := strings.TrimPrefix(filepath.Clean(containerPath), "/")
	cur := realRoot
	if relPath != "" && relPath != "." {
		for _, part := range strings.Split(relPath, "/") {
			if part == "" || part == "." {
				continue
			}
			cur = filepath.Join(cur, part)
			if _, err := os.Lstat(cur); err != nil {
				if os.IsNotExist(err) {
					// Remaining suffix does not exist yet; safe since cur is inside realRoot.
					continue
				}
				return "", err
			}
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", fmt.Errorf("mount target %s symlink error: %w", containerPath, err)
			}
			rel, err := filepath.Rel(realRoot, resolved)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				return "", fmt.Errorf("mount target %s escapes rootfs via symlink", containerPath)
			}
			cur = resolved
		}
	}
	rel, err := filepath.Rel(realRoot, cur)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("mount target %s escapes rootfs", containerPath)
	}
	return cur, nil
}

func applyBindMounts(rootfsDir string, mounts []VolumeMount) error {
	for _, m := range mounts {
		hostInfo, err := os.Stat(m.HostPath)
		if err != nil {
			return fmt.Errorf("stat volume host path %s: %w", m.HostPath, err)
		}
		target := m.ContainerPath
		if rootfsDir != "" {
			resolvedTarget, err := resolveContainedMountTarget(rootfsDir, m.ContainerPath)
			if err != nil {
				return err
			}
			target = resolvedTarget
		}
		if hostInfo.IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("mkdir volume target %s: %w", target, err)
			}
		} else {
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return fmt.Errorf("mkdir volume parent %s: %w", target, err)
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_RDONLY, 0o644)
			if err != nil {
				return fmt.Errorf("touch volume target %s: %w", target, err)
			}
			_ = f.Close()
		}
		if err := syscall.Mount(m.HostPath, target, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
			return fmt.Errorf("bind mount %s -> %s: %w", m.HostPath, target, err)
		}
		if m.ReadOnly {
			flags := uintptr(syscall.MS_BIND | syscall.MS_REMOUNT | syscall.MS_RDONLY)
			if err := syscall.Mount("", target, "", flags, ""); err != nil {
				return fmt.Errorf("remount ro %s: %w", target, err)
			}
		}
	}
	return nil
}

// RunChild finishes namespace setup inside the cloned child and executes the target command.
func RunChild(args []string) int {
	cfg, err := ParseChildArgs(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "godocker child config error: %v\n", err)
		return 1
	}

	if cfg.SyncFD > 0 {
		pipe := os.NewFile(uintptr(cfg.SyncFD), "cgroup-sync")
		if pipe != nil {
			var sig [1]byte
			_, readErr := io.ReadFull(pipe, sig[:])
			_ = pipe.Close()
			if readErr != nil || sig[0] != 'G' {
				return 1
			}
		}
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

	if len(cfg.Mounts) > 0 {
		if err := applyBindMounts(cfg.Rootfs, cfg.Mounts); err != nil {
			fmt.Fprintf(os.Stderr, "bind mounts failed: %v\n", err)
			return 1
		}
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
		_ = os.MkdirAll("/proc", 0o555)
		if err := syscall.Mount("proc", "/proc", "proc", 0, ""); err == nil {
			defer func() { _ = syscall.Unmount("/proc", 0) }()
		}
	}

	if cfg.WorkDir != "" {
		if err := os.Chdir(cfg.WorkDir); err != nil {
			fmt.Fprintf(os.Stderr, "chdir(%s) failed: %v\n", cfg.WorkDir, err)
			return 1
		}
	}

	cmd := exec.Command(cfg.Command[0], cfg.Command[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if len(cfg.Env) > 0 {
		cmd.Env = append(os.Environ(), cfg.Env...)
	}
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
