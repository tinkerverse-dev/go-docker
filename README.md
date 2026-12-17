# go-docker

A minimal Linux container runtime written in Go using direct `syscall` namespaces (`UTS`, `PID`, `MNT`, `IPC`) and cgroups v2 resource controls (`memory.max`, `pids.max`, `cpu.max`) with zero third-party packages.

When invoked via `godocker run`, the runtime re-executes `/proc/self/exe child ...` inside isolated Linux kernel namespaces, applies cgroup limits to `/sys/fs/cgroup/<name>`, optionally switches root filesystem via `chroot`, sets the container hostname, and runs the target binary as PID 1.

## Architecture

```text
cmd/godocker/
`-- main.go                    # CLI entrypoint dispatching run and internal child init
pkg/container/
|-- config.go                  # Config parsing and flag serialization
|-- cgroups_linux.go           # Cgroups v2 controller (memory.max, pids.max, cpu.max)
|-- runtime_linux.go           # Linux namespace clone flags, mount isolation, and exec
|-- runtime_stub.go            # Non-Linux build stub returning ErrLinuxRequired
|-- container_test.go          # Portable config and TestMain child dispatch tests
`-- runtime_linux_test.go      # Linux integration tests for UTS, PID 1, and cgroups v2
```

## Quick Start

On Linux (native host, VM, or privileged container):

```bash
go test -race -v ./...
go build -o /tmp/godocker ./cmd/godocker
sudo /tmp/godocker run --hostname sandbox --memory 64m --pids 32 -- /bin/sh -c "hostname && echo pid=$$"
```

On macOS or Windows, `go test -race ./...` compiles cleanly using `runtime_stub.go`; real Linux namespace and cgroup execution requires a Linux kernel or Linux container VM.

## Scope Boundaries

Networking (`veth` bridge allocation) and overlayfs layer diffs are omitted so namespace creation, root mount privatization, `/proc` mounting, and cgroups v2 hierarchy management stay compact and auditable.

## License

MIT License. See [LICENSE](LICENSE).
