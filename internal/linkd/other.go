//go:build !linux

package linkd

import (
	"fmt"
	"io"
)

// Run fails outside Linux: the link service needs flock and the files of OpenVPN's port-share.
func Run(args []string, stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, "ERROR: the link service runs on Linux only")
	return 1
}
