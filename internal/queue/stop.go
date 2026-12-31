package queue

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// grace 要比 cta 自己收容器的時間長，裡面的 cta check 才來得及收完。
const grace = 15 * time.Second

// stop 請一件工作的全部子程序結束，不理的就強制。
// 用環境變數認，因為瀏覽器之類的會自己開新的行程群組，用群組找不到。
func stop(id string) error {
	pids, err := members(id)
	if err != nil {
		return err
	}
	if err := signal(pids, syscall.SIGTERM); err != nil {
		return err
	}
	for start := time.Now(); len(pids) > 0; {
		time.Sleep(50 * time.Millisecond)
		if pids, err = members(id); err != nil {
			return err
		}
		waited := time.Since(start)
		if waited > 2*grace {
			return fmt.Errorf("行程 %v 結束不了，位子先不讓", pids)
		}
		if waited > grace {
			if err := signal(pids, syscall.SIGKILL); err != nil {
				return err
			}
		}
	}
	return nil
}

func signal(pids []int, sig syscall.Signal) error {
	for _, pid := range pids {
		if err := syscall.Kill(pid, sig); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("結束行程 %d: %w", pid, err)
		}
	}
	return nil
}

func members(id string) ([]int, error) {
	dirs, err := filepath.Glob("/proc/[0-9]*")
	if err != nil {
		return nil, err
	}
	want := []byte(jobEnv + "=" + id)
	var pids []int
	for _, d := range dirs {
		env, err := os.ReadFile(filepath.Join(d, "environ"))
		if err != nil {
			continue // 別人的行程，或剛好結束
		}
		pid, err := strconv.Atoi(filepath.Base(d))
		if err != nil {
			return nil, err
		}
		for kv := range bytes.SplitSeq(env, []byte{0}) {
			if bytes.Equal(kv, want) && pid != os.Getpid() {
				pids = append(pids, pid)
			}
		}
	}
	return pids, nil
}
