//go:build linux

package api

import "syscall"

// freeSpace is how many bytes the file system of dir has free for this process. A test gives its own.
var freeSpace = func(dir string) (int64, error) {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return 0, err
	}
	return int64(fs.Bavail) * int64(fs.Bsize), nil
}
