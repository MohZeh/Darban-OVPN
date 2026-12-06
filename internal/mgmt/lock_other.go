//go:build !linux

package mgmt

import "time"

// lock does nothing where darban-core never runs, so the package still builds there for its checks.
func lock(string, time.Time) (func(), error) { return func() {}, nil }
