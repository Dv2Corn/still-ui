//go:build !unix

package xray

import "os"

func openInboundTLSFile(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
