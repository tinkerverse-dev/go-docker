//go:build !linux

package container

import "io"

// Run returns ErrLinuxRequired on non-Linux hosts where clone(2) namespaces are unavailable.
func Run(cfg Config, stdout, stderr io.Writer) (int, error) {
	if err := cfg.Validate(); err != nil {
		return 1, err
	}
	return 1, ErrLinuxRequired
}

// RunChild returns non-zero on non-Linux builds.
func RunChild(args []string) int {
	return 1
}
