//go:build !windows && !darwin && !linux && !freebsd && !netbsd && !openbsd && !dragonfly

package localguard

import "os"

func tryLock(file *os.File) error { return os.ErrInvalid }
