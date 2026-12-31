package quota

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 每次讀固定大小的區塊，最近有效的事件通常就在檔尾。
const tailBlock = 32 * 1024

// 用最新檔案當基準，工具很久沒開時也能顯示上一次的額度。
const recentSessions = 24 * time.Hour

type codexWindow struct {
	Used    *float64 `json:"used_percent"`
	Minutes int64    `json:"window_minutes"`
	Reset   int64    `json:"resets_at"`
}

func readCodex(path string) (Snapshot, error) {
	type session struct {
		path string
		mod  time.Time
	}
	var latest time.Time
	var files []session
	err := filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && name != path {
				return nil
			}
			return err
		}
		if name == path {
			if !entry.IsDir() {
				return errors.New("不是目錄")
			}
			return nil
		}
		rel, err := filepath.Rel(path, name)
		if err != nil {
			return err
		}
		depth := strings.Count(rel, string(filepath.Separator))
		if entry.IsDir() {
			if depth >= 3 {
				return filepath.SkipDir
			}
			return nil
		}
		if depth != 3 || !entry.Type().IsRegular() || filepath.Ext(name) != ".jsonl" {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		mod := info.ModTime()
		if mod.After(latest) {
			latest = mod
		}
		files = append(files, session{name, mod})
		return nil
	})
	if err != nil {
		return Snapshot{}, errors.New("無法讀取 Codex 工作階段目錄")
	}
	var best Snapshot
	for _, file := range files {
		if latest.Sub(file.mod) > recentSessions {
			continue
		}
		s, err := sessionTail(file.path)
		if err == nil && s.At.After(best.At) {
			best = s
		}
	}
	if best.At.IsZero() {
		return Snapshot{}, errors.New("近期 Codex 工作階段找不到完整的額度資料")
	}
	return best, nil
}

func sessionTail(path string) (Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return Snapshot{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Snapshot{}, err
	}
	const key = `"rate_limits"`
	var prefix [len(key) - 1]byte
	var prefixLen int
	lineEnd := info.Size()
	matched := false
	var buffer [tailBlock + len(key) - 1]byte
	for end := lineEnd; end > 0; {
		start := max(0, end-tailBlock)
		size := int(end - start)
		block := buffer[:size]
		if _, err := f.ReadAt(block, start); err != nil {
			return Snapshot{}, err
		}
		for {
			i := bytes.LastIndexByte(block, '\n')
			fragment := block[i+1:]
			// 檢查跨區塊的欄位名，無關的大行只需要留下幾個字元。
			copy(buffer[len(block):], prefix[:prefixLen])
			matched = matched || bytes.Contains(buffer[i+1:len(block)+prefixLen], []byte(key))
			if i < 0 && start > 0 {
				prefixLen = copy(prefix[:], buffer[:min(len(prefix), len(fragment)+prefixLen)])
				break
			}
			if matched {
				offset := start + int64(i+1)
				line := make([]byte, lineEnd-offset)
				if _, err := f.ReadAt(line, offset); err != nil {
					return Snapshot{}, err
				}
				if s, ok := codexEvent(line); ok {
					return s, nil
				}
			}
			if i < 0 {
				break
			}
			block = block[:i]
			lineEnd = start + int64(i)
			prefixLen, matched = 0, false
		}
		end = start
	}
	return Snapshot{}, io.EOF
}

func codexEvent(line []byte) (Snapshot, bool) {
	var event struct {
		At      time.Time `json:"timestamp"`
		Payload struct {
			Limits struct {
				ID        string       `json:"limit_id"`
				Primary   *codexWindow `json:"primary"`
				Secondary *codexWindow `json:"secondary"`
			} `json:"rate_limits"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(line, &event); err != nil || event.At.IsZero() {
		return Snapshot{}, false
	}
	limits := event.Payload.Limits
	if limits.ID != "codex" || limits.Primary == nil || limits.Secondary == nil {
		return Snapshot{}, false
	}
	s := Snapshot{At: event.At}
	for _, raw := range []*codexWindow{limits.Primary, limits.Secondary} {
		if raw.Minutes <= 0 || raw.Minutes > int64((1<<63-1)/time.Minute) {
			return Snapshot{}, false
		}
		var reset time.Time
		if raw.Reset > 0 {
			reset = time.Unix(raw.Reset, 0)
		}
		w, err := window(time.Duration(raw.Minutes)*time.Minute, raw.Used, reset)
		if err != nil {
			return Snapshot{}, false
		}
		s.Windows = append(s.Windows, w)
	}
	if s.Windows[0].Length == s.Windows[1].Length {
		return Snapshot{}, false
	}
	return s, true
}
