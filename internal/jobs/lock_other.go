//go:build !linux

package jobs

// lock does nothing where darban-core never runs, so the package still builds there for its checks.
func lock(string) (func(), error) { return func() {}, nil }

// held says every run file is held, so nothing is taken for a job that stopped.
func held(string) (bool, error) { return true, nil }
