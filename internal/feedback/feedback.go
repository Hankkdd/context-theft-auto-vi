// Package feedback 收 agent 使用時的意見：哪裡繞、哪個限制礙事、缺什麼資訊。
package feedback

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Note 是一則意見。
type Note struct {
	At      time.Time `json:"at"`
	Project string    `json:"project"`
	From    string    `json:"from,omitempty"` // 哪個模型寫的，自己填
	Text    string    `json:"text"`
}

// file 不放在快取資料夾：清快取不該清掉意見。
func file() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cmp.Or(os.Getenv("XDG_STATE_HOME"), filepath.Join(home, ".local", "state")), "cta", "feedback.jsonl"), nil
}

// Add 接在檔案最後面。一次寫入一整行，同時寫的行程不會互相打斷。
func Add(n Note) error {
	path, err := file()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

// List 依寫入順序回傳全部意見。
func List() ([]Note, error) {
	path, err := file()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var notes []Note
	for s := bufio.NewScanner(f); ; {
		if !s.Scan() {
			return notes, s.Err()
		}
		var n Note
		if err := json.Unmarshal(s.Bytes(), &n); err != nil {
			return nil, err
		}
		notes = append(notes, n)
	}
}
