//go:build !linux

package linkd

import (
	"errors"
	"fmt"
	"io"
)

// Run fails outside Linux: the link service needs flock and the files of OpenVPN's port-share.
func Run(args []string, stdout, stderr io.Writer) int {
	fmt.Fprintln(stderr, "ERROR: the link service runs on Linux only")
	return 1
}

// Links fails outside Linux, as the service does.
func Links(string) ([]Link, error) { return nil, errors.New("the links are kept on Linux only") }
