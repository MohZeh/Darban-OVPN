//go:build linux

package programs

import (
	"os"
	"syscall"
)

// lock holds the directory's lock file until the function it returns is called, so two writers never interleave.
func lock(path string) (func(), error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// ownLike makes f root's, of the group of the folder info: authorized_keys is of the group darban-api, as its folder is.
// A process that is not root, such as a test, leaves it its own.
func ownLike(f *os.File, info os.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || os.Geteuid() != 0 {
		return nil
	}
	return f.Chown(0, int(st.Gid))
}
