//go:build !windows

package cache

import (
	"os"
	"syscall"
)

func tryLock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func unlockFile(f *os.File)    { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
