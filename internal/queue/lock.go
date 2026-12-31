package queue

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// read 讀一張票。拿得到它的鎖，代表發票的行程已經不在。
func read(path string) (t ticket, alive bool, err error) {
	t.id = filepath.Base(path)
	f, err := os.Open(path)
	if err != nil {
		return t, false, err
	}
	defer f.Close()
	err = flock(f)
	if err == nil {
		// 打開之後才正常結束的，檔案已經刪了
		_, err := os.Stat(path)
		return t, false, err
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		return t, false, err
	}
	return t, true, json.NewDecoder(f).Decode(&t.Job)
}

// gate 讓看隊伍和改隊伍一次只有一個行程在做。
func gate(ctx context.Context, dir string) (open func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, gateName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	for {
		err := flock(f)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.Join(err, f.Close())
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(errors.New("排隊時被中斷"), f.Close())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func flock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
