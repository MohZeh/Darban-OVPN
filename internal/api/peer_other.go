//go:build !linux

package api

import (
	"errors"
	"os"
)

// peerUID is known only on Linux, where darban-core runs.
func peerUID(*os.File) (int, error) {
	return -1, errors.New("the caller of a socket is known only on Linux")
}
