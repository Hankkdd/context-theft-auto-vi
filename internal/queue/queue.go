// Package queue 讓這個使用者的重工作排隊，不管是哪個專案開的。
//
// 一件工作一張票，票是一個檔案，由發出它的行程用 flock 鎖著。
// 行程不管怎麼死，鎖都由系統放開，所以位子不會卡住。
package queue

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// jobEnv 標出一件工作的全部子程序，也讓裡面的 cta 知道外層已經有位子。
	jobEnv = "CTA_JOB"
	// maxShared 是可以並行的工作最多同時幾件。
	maxShared = 2

	gateName  = ".gate"
	pollEvery = 300 * time.Millisecond
)

// Job 是要排隊的工作。
type Job struct {
	Name    string    `json:"name"`   // 給等待的人看的
	Shared  bool      `json:"shared"` // 可以和另一件 Shared 一起跑，不和其他的一起
	Started time.Time `json:"started,omitzero"`
}

// Seat 是排到的位子，用完要 Release。
type Seat struct {
	id   string
	path string
	file *os.File // 開著才握有鎖。外層已經有位子時是 nil
}

type ticket struct {
	id string
	Job
}

// Acquire 排隊，排到才回來。先到先跑；等待時把前面有誰印到 w。
func Acquire(ctx context.Context, job Job, w io.Writer) (*Seat, error) {
	dir, err := directory()
	if err != nil {
		return nil, err
	}
	if outer := os.Getenv(jobEnv); outer != "" {
		inside, err := insideOf(ctx, dir, outer, job)
		if err != nil {
			return nil, err
		}
		if inside {
			return &Seat{id: outer}, nil
		}
	}
	s, err := enter(ctx, dir, job)
	if err != nil {
		return nil, err
	}
	if err := s.wait(ctx, dir, job, w); err != nil {
		return nil, errors.Join(err, s.Release())
	}
	return s, nil
}

// Mark 讓之後開的子程序都帶著這件工作的編號。當掉時，下一件靠它收掉留下的子程序。
func (s *Seat) Mark() error { return os.Setenv(jobEnv, s.id) }

// Release 讓出位子。要先刪再關：反過來的話，別人會以為這件是當掉的。
func (s *Seat) Release() error {
	if s.file == nil {
		return nil
	}
	return errors.Join(os.Remove(s.path), s.file.Close())
}

// Stop 結束這件工作還在跑的全部子程序。
func (s *Seat) Stop() error { return stop(s.id) }

// directory 不放在 /tmp：清暫存檔會把鎖一起刪掉，兩件就會同時跑。
func directory() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cmp.Or(os.Getenv("XDG_STATE_HOME"), filepath.Join(home, ".local", "state")), "cta", "queue")
	return dir, os.MkdirAll(dir, 0o700)
}

// insideOf 看外層那件是不是還握著位子。是的話裡面不用再排，不然會自己等自己。
func insideOf(ctx context.Context, dir, id string, job Job) (bool, error) {
	open, err := gate(ctx, dir)
	if err != nil {
		return false, err
	}
	defer open()
	outer, alive, err := read(filepath.Join(dir, filepath.Base(id)))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // 外層已經正常結束，這是它留在背景的
	}
	if err != nil {
		return false, err
	}
	if !alive {
		return false, errors.New("外層的工作已經被中斷，不再往下跑")
	}
	if outer.Shared && !job.Shared {
		return false, errors.New("外層是並行的位子，裡面不能跑獨佔的工作；外層拿掉 -share")
	}
	return true, nil
}

// enter 排到隊伍最後面。
func enter(ctx context.Context, dir string, job Job) (*Seat, error) {
	open, err := gate(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer open()
	entries, err := os.ReadDir(dir) // 照檔名排好，最後一個就是最晚到的
	if err != nil {
		return nil, err
	}
	last := 0
	for _, e := range entries {
		if e.Name() != gateName {
			if _, err := fmt.Sscanf(e.Name(), "%d-", &last); err != nil {
				return nil, fmt.Errorf("%s 不是排隊用的檔案", filepath.Join(dir, e.Name()))
			}
		}
	}
	id := fmt.Sprintf("%012d-%s", last+1, rand.Text())
	s := &Seat{id: id, path: filepath.Join(dir, id)}
	if s.file, err = os.OpenFile(s.path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600); err != nil {
		return nil, err
	}
	if err := errors.Join(flock(s.file), s.write(job)); err != nil {
		return nil, errors.Join(err, s.Release())
	}
	return s, nil
}

func (s *Seat) write(job Job) error {
	b, err := json.Marshal(job)
	if err != nil {
		return err
	}
	if err := s.file.Truncate(0); err != nil {
		return err
	}
	_, err = s.file.WriteAt(b, 0)
	return err
}

func (s *Seat) wait(ctx context.Context, dir string, job Job, w io.Writer) error {
	arrived, shown := time.Now(), ""
	for {
		ahead, err := s.try(ctx, dir, job)
		if err != nil {
			return err
		}
		if ahead == nil {
			if shown != "" {
				fmt.Fprintf(w, "輪到了，等了 %s\n", minutes(time.Since(arrived)))
			}
			return nil
		}
		// 名單變了才再印，等很久也不會洗版
		if key := fmt.Sprint(ahead); key != shown {
			shown = key
			fmt.Fprintln(w, describe(ahead, time.Now()))
		}
		select {
		case <-ctx.Done():
			return errors.New("排隊時被中斷")
		case <-time.After(pollEvery):
		}
	}
}

// try 看輪到了沒。輪到就記下開始時間並回傳 nil，還沒就回傳前面的票。
func (s *Seat) try(ctx context.Context, dir string, job Job) ([]ticket, error) {
	open, err := gate(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer open()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var ahead []ticket
	for _, e := range entries {
		if e.Name() == gateName || e.Name() >= s.id {
			continue
		}
		path := filepath.Join(dir, e.Name())
		t, alive, err := read(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if alive {
			ahead = append(ahead, t)
			continue
		}
		// 當掉的那件，子程序可能還在跑，收掉才算讓位
		if err := stop(t.id); err != nil {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	if !fits(job, ahead) {
		return ahead, nil
	}
	job.Started = time.Now()
	return nil, s.write(job)
}

// fits 只看前面的人。後到的並行工作不能超過先到的獨佔工作，獨佔的才不會一直等不到。
func fits(job Job, ahead []ticket) bool {
	if len(ahead) == 0 {
		return true
	}
	if !job.Shared || len(ahead) >= maxShared {
		return false
	}
	for _, t := range ahead {
		if !t.Shared {
			return false
		}
	}
	return true
}

func describe(ahead []ticket, now time.Time) string {
	items := make([]string, len(ahead))
	for i, t := range ahead {
		state := "還在等"
		if !t.Started.IsZero() {
			state = "已跑 " + minutes(now.Sub(t.Started))
		}
		items[i] = t.Name + "，" + state
	}
	return fmt.Sprintf("前面 %d 件：%s", len(ahead), strings.Join(items, "；"))
}

func minutes(d time.Duration) string {
	if d < time.Minute {
		return "幾秒"
	}
	return fmt.Sprintf("%d 分鐘", int(d.Minutes()))
}
