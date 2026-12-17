//go:build !linux

package programs

// lock does nothing where darban-core never runs, so the package still builds there for its checks.
func lock(string) (func(), error) { return func() {}, nil }
