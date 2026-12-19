package container

import (
	"errors"
	"fmt"
	"math"
	"strconv"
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

// VolumeMount maps a host file or directory into an isolated container path.
type VolumeMount struct {
	HostPath      string
	ContainerPath string
	ReadOnly      bool
}

// String formats VolumeMount as host:container[:ro].
func (m VolumeMount) String() string {
	if m.ReadOnly {
		return m.HostPath + ":" + m.ContainerPath + ":ro"
	}
	return m.HostPath + ":" + m.ContainerPath
}

// ParseVolumeMount parses `host:container[:ro|:rw]` mount specifications.
func ParseVolumeMount(spec string) (VolumeMount, error) {
	if strings.TrimSpace(spec) == "" {
		return VolumeMount{}, errors.New("volume mount spec cannot be empty")
	}
	parts := strings.Split(spec, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return VolumeMount{}, fmt.Errorf("invalid volume spec %q (expected host:container[:ro])", spec)
	}
	readOnly := false
	if len(parts) == 3 {
		switch strings.ToLower(parts[2]) {
		case "ro":
			readOnly = true
		case "rw":
			readOnly = false
		default:
			return VolumeMount{}, fmt.Errorf("invalid volume mode %q (expected ro or rw)", parts[2])
		}
	}
	m := VolumeMount{
		HostPath:      parts[0],
		ContainerPath: parts[1],
		ReadOnly:      readOnly,
	}
	if err := m.Validate(); err != nil {
		return VolumeMount{}, err
	}
	return m, nil
}

// Validate checks host and container bind-mount path safety.
func (m VolumeMount) Validate() error {
	if strings.TrimSpace(m.HostPath) == "" {
		return errors.New("volume host path cannot be empty")
	}
	if !strings.HasPrefix(m.ContainerPath, "/") {
		return fmt.Errorf("volume container path %q must be absolute", m.ContainerPath)
	}
	for _, seg := range strings.Split(m.ContainerPath, "/") {
		if seg == ".." {
			return fmt.Errorf("volume container path %q cannot contain '..'", m.ContainerPath)
		}
	}
	return nil
}

// ParseByteSize parses byte quantities such as "67108864", "64m", "512k", or "1g".
func ParseByteSize(raw string) (int64, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" || s == "0" {
		return 0, nil
	}
	mult := int64(1)
	switch {
	case strings.HasSuffix(s, "kb"):
		mult = 1024
		s = strings.TrimSuffix(s, "kb")
	case strings.HasSuffix(s, "mb"):
		mult = 1024 * 1024
		s = strings.TrimSuffix(s, "mb")
	case strings.HasSuffix(s, "gb"):
		mult = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "gb")
	case strings.HasSuffix(s, "k"):
		mult = 1024
		s = strings.TrimSuffix(s, "k")
	case strings.HasSuffix(s, "m"):
		mult = 1024 * 1024
		s = strings.TrimSuffix(s, "m")
	case strings.HasSuffix(s, "g"):
		mult = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "g")
	case strings.HasSuffix(s, "b"):
		s = strings.TrimSuffix(s, "b")
	}
	if s == "" {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid byte size %q", raw)
	}
	if mult > 1 && n > math.MaxInt64/mult {
		return 0, fmt.Errorf("byte size %q overflows int64", raw)
	}
	return n * mult, nil
}

// Config defines container isolation and target process execution settings.
type Config struct {
	Name      string
	Hostname  string
	Rootfs    string
	RootfsTar string
	WorkDir   string
	MountProc bool
	Env       []string
	Mounts    []VolumeMount
	Limits    CgroupLimits
	StateDir  string
	SyncFD    int
	Command   []string
}

// Validate checks container runtime invariants before launching namespaces.
func (c Config) Validate() error {
	if len(c.Command) == 0 || strings.TrimSpace(c.Command[0]) == "" {
		return errors.New("container command cannot be empty")
	}
	if c.Name != "" {
		if c.Name == "." || strings.Contains(c.Name, "/") || strings.Contains(c.Name, "\\") || strings.Contains(c.Name, "..") {
			return fmt.Errorf("invalid container name %q", c.Name)
		}
		for _, r := range c.Name {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
				continue
			}
			return fmt.Errorf("invalid character %q in container name %q", r, c.Name)
		}
	}
	if len(c.Hostname) > 64 || strings.ContainsAny(c.Hostname, " \t\r\n\x00") {
		return fmt.Errorf("invalid hostname %q", c.Hostname)
	}
	if c.Rootfs != "" && c.RootfsTar != "" {
		return errors.New("cannot specify both rootfs directory and rootfs tar archive")
	}
	if c.WorkDir != "" && !strings.HasPrefix(c.WorkDir, "/") {
		return fmt.Errorf("workdir %q must be an absolute path", c.WorkDir)
	}
	if c.Limits.MemoryMaxBytes < 0 || c.Limits.PidsMax < 0 || c.Limits.CPUQuotaUS < 0 || c.Limits.CPUPeriodUS < 0 {
		return errors.New("cgroup limits cannot be negative")
	}
	for _, kv := range c.Env {
		if !strings.Contains(kv, "=") || strings.HasPrefix(kv, "=") {
			return fmt.Errorf("invalid env var %q (expected KEY=VALUE)", kv)
		}
	}
	for _, m := range c.Mounts {
		if err := m.Validate(); err != nil {
			return err
		}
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
		"--workdir", c.WorkDir,
		fmt.Sprintf("--mem=%d", c.Limits.MemoryMaxBytes),
		fmt.Sprintf("--pids=%d", c.Limits.PidsMax),
		fmt.Sprintf("--cpu-quota=%d", c.Limits.CPUQuotaUS),
		fmt.Sprintf("--cpu-period=%d", c.Limits.CPUPeriodUS),
	}
	if c.MountProc {
		args = append(args, "--mount-proc")
	}
	if c.SyncFD > 0 {
		args = append(args, fmt.Sprintf("--sync-fd=%d", c.SyncFD))
	}
	for _, kv := range c.Env {
		args = append(args, "--env", kv)
	}
	for _, m := range c.Mounts {
		args = append(args, "--mount", m.String())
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
		case tok == "--workdir" && i+1 < len(args):
			cfg.WorkDir = args[i+1]
			i += 2
		case tok == "--env" && i+1 < len(args):
			cfg.Env = append(cfg.Env, args[i+1])
			i += 2
		case tok == "--mount" && i+1 < len(args):
			m, err := ParseVolumeMount(args[i+1])
			if err != nil {
				return cfg, err
			}
			cfg.Mounts = append(cfg.Mounts, m)
			i += 2
		case tok == "--mount-proc":
			cfg.MountProc = true
			i++
		case strings.HasPrefix(tok, "--sync-fd="):
			v, err := strconv.Atoi(strings.TrimPrefix(tok, "--sync-fd="))
			if err != nil || v < 0 {
				return cfg, fmt.Errorf("invalid --sync-fd value %q", tok)
			}
			cfg.SyncFD = v
			i++
		case strings.HasPrefix(tok, "--mem="):
			v, err := strconv.ParseInt(strings.TrimPrefix(tok, "--mem="), 10, 64)
			if err != nil {
				return cfg, fmt.Errorf("invalid --mem value %q: %w", tok, err)
			}
			cfg.Limits.MemoryMaxBytes = v
			i++
		case strings.HasPrefix(tok, "--pids="):
			v, err := strconv.ParseInt(strings.TrimPrefix(tok, "--pids="), 10, 64)
			if err != nil {
				return cfg, fmt.Errorf("invalid --pids value %q: %w", tok, err)
			}
			cfg.Limits.PidsMax = v
			i++
		case strings.HasPrefix(tok, "--cpu-quota="):
			v, err := strconv.ParseInt(strings.TrimPrefix(tok, "--cpu-quota="), 10, 64)
			if err != nil {
				return cfg, fmt.Errorf("invalid --cpu-quota value %q: %w", tok, err)
			}
			cfg.Limits.CPUQuotaUS = v
			i++
		case strings.HasPrefix(tok, "--cpu-period="):
			v, err := strconv.ParseInt(strings.TrimPrefix(tok, "--cpu-period="), 10, 64)
			if err != nil {
				return cfg, fmt.Errorf("invalid --cpu-period value %q: %w", tok, err)
			}
			cfg.Limits.CPUPeriodUS = v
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
