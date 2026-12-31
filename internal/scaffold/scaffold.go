// Package scaffold 把一個範本資料夾複製到專案裡。它不認得任何語言。
package scaffold

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
)

const (
	common = "common"
	// nextName 只印出來、不複製：套用之後接下來要做什麼。
	nextName = "_next.txt"
	// suffix 讓範本裡的 go.mod、.go、.gitignore 這類檔案不被工具當成這個 repo 自己的。
	suffix      = ".tmpl"
	placeholder = "{{name}}"
)

// Result 是一次套用做了什麼。
type Result struct {
	Created, Kept []string
	Next          string
}

// Names 列出有哪些範本。
func Names(templates fs.FS) ([]string, error) {
	entries, err := fs.ReadDir(templates, ".")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != common {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// ProjectName 把資料夾名稱轉成小寫，只留英數和 -。
func ProjectName(dir string) (string, error) {
	name := strings.Trim(strings.Map(func(r rune) rune {
		if r == '-' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, strings.ToLower(path.Base(dir))), "-")
	if name == "" {
		return "", fmt.Errorf("資料夾 %q 沒有英文或數字，做不出專案名稱", dir)
	}
	return name, nil
}

// Apply 把 common 和範本 template 複製到 dir。已經存在的檔案一律不動。
func Apply(templates fs.FS, template, dir, name string) (Result, error) {
	var r Result
	names, err := Names(templates)
	if err != nil {
		return r, err
	}
	if !slices.Contains(names, template) {
		return r, fmt.Errorf("沒有範本 %q，可以用的有：%s", template, strings.Join(names, "、"))
	}

	files := map[string][]byte{} // 範本自己的檔案蓋過 common 的同名檔
	var next [2]string
	for i, source := range []string{common, template} {
		err := fs.WalkDir(templates, source, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := fs.ReadFile(templates, p)
			if err != nil {
				return err
			}
			text := strings.ReplaceAll(string(b), placeholder, name)
			target := strings.TrimPrefix(p, source+"/")
			if target == nextName {
				next[i] = text
				return nil
			}
			target = strings.TrimSuffix(strings.ReplaceAll(target, placeholder, name), suffix)
			files[target] = []byte(text)
			return nil
		})
		if err != nil {
			return r, err
		}
	}
	// 範本的步驟（例如安裝套件）要先做
	r.Next = next[1] + next[0]

	// os.Root：專案裡指到外面的符號連結不會讓檔案寫到別處
	root, err := os.OpenRoot(dir)
	if err != nil {
		return r, err
	}
	defer root.Close()
	for _, target := range slices.Sorted(maps.Keys(files)) {
		created, err := create(root, target, files[target])
		if err != nil {
			return r, fmt.Errorf("寫 %s: %w", target, err)
		}
		if created {
			r.Created = append(r.Created, target)
		} else {
			r.Kept = append(r.Kept, target)
		}
	}
	return r, nil
}

// create 寫一個新檔；已經有同名的東西就回傳 false。
func create(root *os.Root, name string, content []byte) (bool, error) {
	if _, err := root.Lstat(name); err == nil {
		return false, nil
	}
	if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
		return false, err
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return false, err
	}
	_, err = f.Write(content)
	return true, errors.Join(err, f.Close())
}
