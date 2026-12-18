//go:build !linux

package programs

import "os"

// lock does nothing where darban-core never runs, so the package still builds there for its checks.
func lock(string) (func(), error) { return func() {}, nil }

// ownLike leaves the file as it is where darban-core never runs.
func ownLike(*os.File, os.FileInfo) error { return nil }
