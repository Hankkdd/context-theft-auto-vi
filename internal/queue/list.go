package queue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// List 說明現在誰在跑、誰在等，照順序一件一行。只看不動。
func List(ctx context.Context) ([]string, error) {
	dir, err := directory()
	if err != nil {
		return nil, err
	}
	open, err := gate(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer open()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, e := range entries {
		if e.Name() == gateName {
			continue
		}
		t, alive, err := read(filepath.Join(dir, e.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if alive { // 當掉的留給下一件收
			lines = append(lines, t.describe(time.Now()))
		}
	}
	return lines, nil
}

func (t ticket) describe(now time.Time) string {
	if t.Started.IsZero() {
		return t.Name + "，還在等"
	}
	return t.Name + "，已跑 " + minutes(now.Sub(t.Started))
}

func describe(ahead []ticket, now time.Time) string {
	items := make([]string, len(ahead))
	for i, t := range ahead {
		items[i] = t.describe(now)
	}
	return fmt.Sprintf("前面 %d 件：%s", len(ahead), strings.Join(items, "；"))
}

func minutes(d time.Duration) string {
	if d < time.Minute {
		return "幾秒"
	}
	return fmt.Sprintf("%d 分鐘", int(d.Minutes()))
}
