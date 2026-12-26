# go-docker

[![CI](https://github.com/tinkerverse-dev/go-docker/actions/workflows/ci.yml/badge.svg)](https://github.com/tinkerverse-dev/go-docker/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

A Linux container runtime written in pure Go (zero external modules) using direct `syscall` namespace isolation (`UTS`, `PID`, `MNT`, `IPC`), cgroups v2 resource controls (`memory.max`, `pids.max`, `cpu.max`), read-write and read-only bind mounts, tar/tar.gz rootfs extraction with path-traversal guards, and local `ps`/`logs`/`rm` state tracking.

## Architecture

```text
  godocker run [flags] -- <cmd>
         |
         +--> [optional] pkg/rootfs: extract .tar/.tar.gz rootfs (zip-slip guarded)
         +--> [optional] pkg/state:  write running meta.json + open container.log
         +--> create sync pipe (FD 3)
         +--> clone(CLONE_NEWUTS | CLONE_NEWPID | CLONE_NEWNS | CLONE_NEWIPC)
         |         |
         |         v
         |    /proc/self/exe child --sync-fd=3 ...   (PID 1 in new PID namespace)
         |         |  blocks on FD 3 until parent attaches cgroup
         |<--------+
         |
         +--> parent calls SetupCgroupV2(name, limits, childPID) in outer PID ns
         +--> parent writes "G" to sync pipe -> child unblocks:
         |         1. mount("/", MS_REC | MS_PRIVATE)
         |         2. sethostname(cfg.Hostname)
         |         3. bind mounts (-v host:container[:ro])
         |         4. chroot(rootfs) + mount("proc", "/proc") + chdir(workdir)
         |         5. execute target command & propagate exit status
         |
         +--> parent Wait() -> CleanupCgroupV2(name) -> update state meta.json
```

## Package Layout

```text
cmd/godocker/
|-- main.go                  # CLI entrypoint: run, ps, logs, rm, and child init
`-- main_test.go             # CLI flag validation and state subcommand tests
pkg/container/
|-- config.go                # Config validation, byte-size suffixes, volume spec parser
|-- cgroups_linux.go         # Cgroups v2 controller (no-internal-processes safe)
|-- runtime_linux.go         # Namespace clone, parent-child sync pipe, bind mounts, chroot
|-- runtime_stub.go          # Non-Linux build stub returning ErrLinuxRequired
|-- container_test.go        # Portable config/parser/stub tests + TestMain child target
`-- runtime_linux_test.go    # Live Linux UTS/PID/cgroups/bind-mount/exit-code tests
pkg/rootfs/
|-- rootfs.go                # .tar and .tar.gz extractor with traversal & symlink checks
`-- rootfs_test.go           # Archive round-trip and zip-slip rejection tests
pkg/state/
|-- state.go                 # Atomic JSON container metadata and container.log store
`-- state_test.go            # Lifecycle, name validation, and concurrency tests
```

## Quick Start

On Linux (native host, VM, or privileged container):

```bash
go test -count=1 -race -v ./...
go build -o /tmp/godocker ./cmd/godocker

sudo /tmp/godocker run \
  --name demo1 \
  --hostname sandbox \
  --memory 64m \
  --pids 32 \
  --cpu-quota 50000 \
  --mount-proc \
  --state-dir /tmp/godocker-state \
  -e APP=demo \
  -v /tmp/hostvol:/mnt/vol:ro \
  -- /bin/sh -c 'echo host=$(hostname) pid=$$ app=$APP vol=$(cat /mnt/vol/msg.txt)'

sudo /tmp/godocker ps --state-dir /tmp/godocker-state
sudo /tmp/godocker logs --state-dir /tmp/godocker-state demo1
sudo /tmp/godocker rm --state-dir /tmp/godocker-state demo1
```

Sample output observed on Ubuntu 24.04 Linux (`arm64`, delegated cgroups v2):

```text
host=sandbox pid=8 app=demo vol=hello-from-host-ro mem=67108864 pids=32 cpu=50000 100000
NAME   STATUS  EXIT  HOSTNAME  COMMAND
demo1  exited  0     sandbox   /bin/sh -c echo host=$(hostname) ...
```

Running with a compressed rootfs archive (`--rootfs-tar` containing a static binary at `/bin/hello`):

```text
CHROOT_LIVE host=tarbox pid=8 root_entries=2
```

On macOS or Windows, `go test -race ./...` compiles and runs all portable tests via `runtime_stub.go`; live namespace and cgroup tests require a Linux kernel with `CAP_SYS_ADMIN`.

## Design Trade-offs

- **Parent-side cgroup attachment**: Cgroup setup and cleanup run in the parent process synchronized over an inherited pipe (FD 3) instead of inside the child. This avoids `EOPNOTSUPP` when attaching across PID namespaces and avoids `EBUSY` when removing the cgroup directory after exit.
- **No-internal-processes guard**: On Linux 6.x, writing `+cpu` or `+pids` into `cgroup.subtree_control` while root `cgroup.procs` is non-empty marks child cgroups `domain invalid`. `SetupCgroupV2` only enables root subtree controllers when root `cgroup.procs` is empty.
- **Child supervision**: `RunChild` acts as PID 1 inside the new PID namespace and runs the target binary as a child process so `/proc` can be unmounted cleanly on exit.
- **Scope limits**: Virtual ethernet (`veth`) bridge networking, OCI image registry pulls, and OverlayFS copy-on-write layers are intentionally omitted to keep kernel primitives compact and auditable.

## License

MIT License. See [LICENSE](LICENSE).
