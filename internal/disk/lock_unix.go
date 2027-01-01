//go:build linux || darwin

package disk

import (
	"os"
	"syscall"
)

// lockFile takes a lock that the system releases by itself when the process
// dies, so a crash never leaves the folder locked.
func lockFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
