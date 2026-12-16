//go:build !linux

package api

import "math"

// freeSpace finds room everywhere darban-core never runs, so the package still builds there for its checks.
var freeSpace = func(string) (int64, error) { return math.MaxInt64, nil }
