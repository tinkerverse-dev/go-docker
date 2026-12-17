//go:build linux

package container

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

const defaultCgroupRoot = "/sys/fs/cgroup"

// CgroupHandle manages a cgroups v2 slice lifecycle for one container.
type CgroupHandle struct {
	Path string
}

func writeCgroupControlFile(path, val string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(val)
	return err
}

// SetupCgroupV2 creates a cgroup v2 directory under /sys/fs/cgroup and configures delegated resource limits.
func SetupCgroupV2(name string, limits CgroupLimits, pid int) (*CgroupHandle, error) {
	if name == "" {
		name = fmt.Sprintf("godocker-%d", pid)
	}
	// Best-effort enable controllers on root cgroup if kernel permits delegation.
	for _, ctrl := range []string{"+memory", "+pids", "+cpu"} {
		_ = writeCgroupControlFile(filepath.Join(defaultCgroupRoot, "cgroup.subtree_control"), ctrl)
	}
	cgPath := filepath.Join(defaultCgroupRoot, name)
	if err := os.MkdirAll(cgPath, 0o755); err != nil {
		return nil, fmt.Errorf("create cgroup %s: %w", cgPath, err)
	}

	if limits.MemoryMaxBytes > 0 {
		val := strconv.FormatInt(limits.MemoryMaxBytes, 10)
		if err := writeCgroupControlFile(filepath.Join(cgPath, "memory.max"), val); err != nil && !os.IsNotExist(err) {
			_ = os.Remove(cgPath)
			return nil, fmt.Errorf("set memory.max: %w", err)
		}
	}
	if limits.PidsMax > 0 {
		val := strconv.FormatInt(limits.PidsMax, 10)
		if err := writeCgroupControlFile(filepath.Join(cgPath, "pids.max"), val); err != nil && !os.IsNotExist(err) {
			_ = os.Remove(cgPath)
			return nil, fmt.Errorf("set pids.max: %w", err)
		}
	}
	if limits.CPUQuotaUS > 0 {
		period := limits.CPUPeriodUS
		if period <= 0 {
			period = 100000
		}
		val := fmt.Sprintf("%d %d", limits.CPUQuotaUS, period)
		if err := writeCgroupControlFile(filepath.Join(cgPath, "cpu.max"), val); err != nil && !os.IsNotExist(err) {
			_ = os.Remove(cgPath)
			return nil, fmt.Errorf("set cpu.max: %w", err)
		}
	}

	if err := writeCgroupControlFile(filepath.Join(cgPath, "cgroup.procs"), strconv.Itoa(pid)); err != nil {
		_ = os.Remove(cgPath)
		return nil, fmt.Errorf("attach pid to cgroup.procs: %w", err)
	}
	return &CgroupHandle{Path: cgPath}, nil
}

// Cleanup removes the cgroup directory after processes inside it have exited.
func (h *CgroupHandle) Cleanup() error {
	if h == nil || h.Path == "" {
		return nil
	}
	return os.Remove(h.Path)
}
