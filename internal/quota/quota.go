// Package quota 讀各家工具存在本機的額度資料，統一成視窗。
package quota

import (
	"fmt"
	"math"
	"time"
)

type Snapshot struct {
	At      time.Time
	Windows []Window
}

type Window struct {
	Length time.Duration
	Used   float64
	Reset  time.Time
}

type Reader func(path string) (Snapshot, error)

func Lookup(kind string) (Reader, bool) {
	switch kind {
	case "claude":
		return readClaude, true
	case "codex":
		return readCodex, true
	default:
		return nil, false
	}
}

func window(length time.Duration, used *float64, reset time.Time) (Window, error) {
	if length <= 0 || used == nil || math.IsNaN(*used) || *used < 0 {
		return Window{}, fmt.Errorf("額度視窗缺少有效的長度或已用百分比")
	}
	// 超用時可能回報超過 100%，不能當成讀不到，不然用完的帳號會被當正常
	return Window{Length: length, Used: min(*used, 100), Reset: reset}, nil
}
