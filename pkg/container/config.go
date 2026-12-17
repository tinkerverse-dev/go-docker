package container

import (
	"errors"
	"fmt"
	"strings"
)

// ErrLinuxRequired indicates Linux kernel namespaces and cgroups are required to run containers.
var ErrLinuxRequired = errors.New("linux kernel required for container namespaces and cgroups")

// CgroupLimits bounds container memory, PID count, and CPU quota in cgroups v2.
type CgroupLimits struct {
	MemoryMaxBytes int64
	PidsMax        int64
	CPUQuotaUS     int64
	CPUPeriodUS    int64
}

// Config defines container isolation and target process execution settings.
type Config struct {
	Name      string
	Hostname  string
	Rootfs    string
	MountProc bool
	Limits    CgroupLimits
	Command   []string
}

// Validate checks container runtime invariants before launching namespaces.
func (c Config) Validate() error {
	if len(c.Command) == 0 || strings.TrimSpace(c.Command[0]) == "" {
		return errors.New("container command cannot be empty")
	}
	if strings.Contains(c.Name, "/") || strings.Contains(c.Name, "..") {
		return fmt.Errorf("invalid container name %q", c.Name)
	}
	if c.Limits.MemoryMaxBytes < 0 || c.Limits.PidsMax < 0 {
		return errors.New("cgroup limits cannot be negative")
	}
	return nil
}

// ChildArgs encodes Config into deterministic command-line arguments for `/proc/self/exe child`.
func (c Config) ChildArgs() []string {
	args := []string{
		"child",
		"--name", c.Name,
		"--hostname", c.Hostname,
		"--rootfs", c.Rootfs,
		fmt.Sprintf("--mem=%d", c.Limits.MemoryMaxBytes),
		fmt.Sprintf("--pids=%d", c.Limits.PidsMax),
		fmt.Sprintf("--cpu-quota=%d", c.Limits.CPUQuotaUS),
		fmt.Sprintf("--cpu-period=%d", c.Limits.CPUPeriodUS),
	}
	if c.MountProc {
		args = append(args, "--mount-proc")
	}
	args = append(args, "--")
	args = append(args, c.Command...)
	return args
}

// ParseChildArgs reconstructs Config inside the cloned child process.
func ParseChildArgs(args []string) (Config, error) {
	cfg := Config{Limits: CgroupLimits{CPUPeriodUS: 100000}}
	i := 0
	for i < len(args) {
		tok := args[i]
		if tok == "--" {
			i++
			break
		}
		switch {
		case tok == "--name" && i+1 < len(args):
			cfg.Name = args[i+1]
			i += 2
		case tok == "--hostname" && i+1 < len(args):
			cfg.Hostname = args[i+1]
			i += 2
		case tok == "--rootfs" && i+1 < len(args):
			cfg.Rootfs = args[i+1]
			i += 2
		case tok == "--mount-proc":
			cfg.MountProc = true
			i++
		case strings.HasPrefix(tok, "--mem="):
			_, _ = fmt.Sscanf(strings.TrimPrefix(tok, "--mem="), "%d", &cfg.Limits.MemoryMaxBytes)
			i++
		case strings.HasPrefix(tok, "--pids="):
			_, _ = fmt.Sscanf(strings.TrimPrefix(tok, "--pids="), "%d", &cfg.Limits.PidsMax)
			i++
		case strings.HasPrefix(tok, "--cpu-quota="):
			_, _ = fmt.Sscanf(strings.TrimPrefix(tok, "--cpu-quota="), "%d", &cfg.Limits.CPUQuotaUS)
			i++
		case strings.HasPrefix(tok, "--cpu-period="):
			_, _ = fmt.Sscanf(strings.TrimPrefix(tok, "--cpu-period="), "%d", &cfg.Limits.CPUPeriodUS)
			i++
		default:
			return cfg, fmt.Errorf("unexpected child argument %q", tok)
		}
	}
	if i < len(args) {
		cfg.Command = append([]string(nil), args[i:]...)
	}
	return cfg, cfg.Validate()
}
