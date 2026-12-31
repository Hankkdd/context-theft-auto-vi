// Package record 在本機記下每份內容的檢查結果，用 git tree 雜湊認內容。
package record

import (
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// keep 是最多留幾筆。要貼的通常是剛跑完的結果，留這些遠遠夠用。
const keep = 500

// Result 是一次檢查的摘要。
type Result struct {
	Steps  int           `json:"steps"`
	Passed int           `json:"passed"`
	Took   time.Duration `json:"took"`
	At     time.Time     `json:"at"`
}

// dir 不能放在各專案的快取裡：那個資料夾掛進容器，被檢查的程式可以偽造結果。
// 專案名不能用 . 開頭，所以不會撞名。
func dir() (string, error) {
	cache, err := os.UserCacheDir()
	return filepath.Join(cache, "cta", ".results"), err
}

// Save 記下 tree 的結果，蓋掉同一份內容之前的紀錄。
func Save(tree string, r Result) error {
	d, err := dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// 先寫到別的檔再改名，同時讀的人才不會看到寫一半的內容
	f, err := os.CreateTemp(d, "tmp-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // 改名成功後本來就不在了
	_, err = f.Write(b)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), filepath.Join(d, tree)); err != nil {
		return err
	}
	return prune(d)
}

// Load 找 tree 的紀錄，沒有的話 found 是 false。
func Load(tree string) (r Result, found bool, err error) {
	d, err := dir()
	if err != nil {
		return r, false, err
	}
	b, err := os.ReadFile(filepath.Join(d, tree))
	if errors.Is(err, fs.ErrNotExist) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	err = json.Unmarshal(b, &r)
	return r, err == nil, err
}

// prune 只留最新的 keep 筆。別的行程可能同時在清，檔案不見了不算錯。
func prune(d string) error {
	entries, err := os.ReadDir(d)
	if err != nil || len(entries) <= keep {
		return err
	}
	var files []fs.FileInfo
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			files = append(files, info)
		}
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int {
		return cmp.Compare(b.ModTime().UnixNano(), a.ModTime().UnixNano())
	})
	for _, f := range files[min(keep, len(files)):] {
		if err := os.Remove(filepath.Join(d, f.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
