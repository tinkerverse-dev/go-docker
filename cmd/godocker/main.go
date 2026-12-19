package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/tinkerverse-dev/go-docker/pkg/container"
	"github.com/tinkerverse-dev/go-docker/pkg/state"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func defaultStateDir() string {
	return filepath.Join(os.TempDir(), "godocker-state")
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: godocker <run|ps|logs|rm> [flags] [-- <cmd> [args...]]")
	fmt.Fprintln(w, "  run   [--name n] [--hostname h] [--rootfs dir] [--rootfs-tar file] [--memory 64m] [--pids n]")
	fmt.Fprintln(w, "        [--cpu-quota us] [--cpu-period us] [-v host:container[:ro]] [-e KEY=VAL] [-w /dir]")
	fmt.Fprintln(w, "        [--mount-proc] [--state-dir dir] -- <cmd> [args...]")
	fmt.Fprintln(w, "  ps    [--state-dir dir]")
	fmt.Fprintln(w, "  logs  [--state-dir dir] <name>")
	fmt.Fprintln(w, "  rm    [--state-dir dir] <name>")
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		printUsage(stderr)
		return 2
	}

	switch args[0] {
	case "child":
		return container.RunChild(args[1:])
	case "run":
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		fs.SetOutput(stderr)
		name := fs.String("name", "", "container name and cgroup slice")
		hostname := fs.String("hostname", "container", "isolated UTS hostname")
		rootfsDir := fs.String("rootfs", "", "optional root filesystem directory")
		rootfsTar := fs.String("rootfs-tar", "", "optional .tar or .tar.gz root filesystem archive")
		workdir := fs.String("workdir", "", "working directory inside container")
		fs.StringVar(workdir, "w", "", "working directory inside container")
		memStr := fs.String("memory", "0", "cgroups v2 memory.max (bytes or suffix k/m/g)")
		fs.StringVar(memStr, "mem", "0", "alias for --memory")
		pids := fs.Int64("pids", 0, "cgroups v2 pids.max")
		cpuQuota := fs.Int64("cpu-quota", 0, "cgroups v2 cpu.max quota in microseconds")
		cpuPeriod := fs.Int64("cpu-period", 100000, "cgroups v2 cpu.max period in microseconds")
		mountProc := fs.Bool("mount-proc", false, "mount fresh procfs inside PID/mount namespaces")
		stateDir := fs.String("state-dir", "", "optional directory for container ps/logs metadata")

		var volFlags, envFlags stringSliceFlag
		fs.Var(&volFlags, "volume", "bind mount host:container[:ro]")
		fs.Var(&volFlags, "v", "alias for --volume")
		fs.Var(&envFlags, "env", "environment variable KEY=VALUE")
		fs.Var(&envFlags, "e", "alias for --env")

		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}

		memBytes, err := container.ParseByteSize(*memStr)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 2
		}
		var mounts []container.VolumeMount
		for _, spec := range volFlags {
			m, err := container.ParseVolumeMount(spec)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 2
			}
			mounts = append(mounts, m)
		}

		cfg := container.Config{
			Name:      *name,
			Hostname:  *hostname,
			Rootfs:    *rootfsDir,
			RootfsTar: *rootfsTar,
			WorkDir:   *workdir,
			MountProc: *mountProc,
			Env:       envFlags,
			Mounts:    mounts,
			StateDir:  *stateDir,
			Limits: container.CgroupLimits{
				MemoryMaxBytes: memBytes,
				PidsMax:        *pids,
				CPUQuotaUS:     *cpuQuota,
				CPUPeriodUS:    *cpuPeriod,
			},
			Command: fs.Args(),
		}
		code, err := container.Run(cfg, stdout, stderr)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
		}
		return code

	case "ps":
		fs := flag.NewFlagSet("ps", flag.ContinueOnError)
		fs.SetOutput(stderr)
		stateDir := fs.String("state-dir", defaultStateDir(), "container state directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		records, err := state.New(*stateDir).List()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "NAME\tSTATUS\tEXIT\tHOSTNAME\tCOMMAND")
		for _, r := range records {
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", r.Name, r.Status, r.ExitCode, r.Hostname, strings.Join(r.Command, " "))
		}
		_ = tw.Flush()
		return 0

	case "logs":
		fs := flag.NewFlagSet("logs", flag.ContinueOnError)
		fs.SetOutput(stderr)
		stateDir := fs.String("state-dir", defaultStateDir(), "container state directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: godocker logs [--state-dir dir] <name>")
			return 2
		}
		out, err := state.New(*stateDir).ReadLogs(fs.Arg(0))
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		_, _ = io.WriteString(stdout, out)
		return 0

	case "rm":
		fs := flag.NewFlagSet("rm", flag.ContinueOnError)
		fs.SetOutput(stderr)
		stateDir := fs.String("state-dir", defaultStateDir(), "container state directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if fs.NArg() != 1 {
			fmt.Fprintln(stderr, "usage: godocker rm [--state-dir dir] <name>")
			return 2
		}
		if err := state.New(*stateDir).Remove(fs.Arg(0)); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "removed %s\n", fs.Arg(0))
		return 0

	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
