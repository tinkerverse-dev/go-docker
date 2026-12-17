package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/tinkerverse-dev/go-docker/pkg/container"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: godocker run [--hostname name] [--rootfs dir] [--mem bytes] [--pids n] -- <cmd> [args...]")
		os.Exit(2)
	}

	switch os.Args[1] {
	case "child":
		os.Exit(container.RunChild(os.Args[2:]))
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		name := fs.String("name", "", "container cgroup name")
		hostname := fs.String("hostname", "container", "isolated UTS hostname")
		rootfs := fs.String("rootfs", "", "optional root filesystem directory")
		mem := fs.Int64("mem", 0, "cgroups v2 memory.max in bytes")
		pids := fs.Int64("pids", 0, "cgroups v2 pids.max")
		mountProc := fs.Bool("mount-proc", false, "mount fresh procfs inside PID/mount namespaces")
		_ = fs.Parse(os.Args[2:])

		cfg := container.Config{
			Name:      *name,
			Hostname:  *hostname,
			Rootfs:    *rootfs,
			MountProc: *mountProc,
			Limits: container.CgroupLimits{
				MemoryMaxBytes: *mem,
				PidsMax:        *pids,
			},
			Command: fs.Args(),
		}
		code, err := container.Run(cfg, os.Stdout, os.Stderr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
		}
		os.Exit(code)
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n", os.Args[1])
		os.Exit(2)
	}
}
