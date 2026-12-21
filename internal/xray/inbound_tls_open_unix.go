//go:build unix

package xray

import (
	"os"

	"golang.org/x/sys/unix"
)

func openInboundTLSFile(root *os.Root, name string) (*os.File, error) {
	// A replacement with a pipe between Lstat and open must not block.
	return root.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
}
