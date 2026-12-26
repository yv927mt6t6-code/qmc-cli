package localguard

import (
	"errors"
	"os"
	"path/filepath"
	"time"
)

var ErrBusy = errors.New("操作正在进行，请稍后重试")

func Acquire(path string, wait time.Duration) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err = tryLock(file)
		if err == nil {
			return file, nil
		}
		if !errors.Is(err, ErrBusy) || !time.Now().Before(deadline) {
			file.Close()
			return nil, err
		}
		time.Sleep(min(20*time.Millisecond, time.Until(deadline)))
	}
}
