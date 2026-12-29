//go:build !windows

package settings

import (
	"os"
	"syscall"
)

// lockFile takes an exclusive advisory lock on f (flock(2)).
func acquireFileLock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
}

func releaseFileLock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
