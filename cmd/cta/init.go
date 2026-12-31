package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"cta/internal/project"
	"cta/internal/scaffold"
	"cta/templates"
)

// runInit 把範本套到目前的 git repo。
func runInit(args []string, w io.Writer) (int, error) {
	if len(args) != 1 {
		names, err := scaffold.Names(templates.FS)
		if err != nil {
			return 2, err
		}
		return 2, fmt.Errorf("用法：cta init <範本>，可以用的有：%s", strings.Join(names, "、"))
	}
	dir, err := repoRoot()
	if err != nil {
		return 2, err
	}
	name, err := scaffold.ProjectName(dir)
	if err != nil {
		return 2, err
	}
	r, err := scaffold.Apply(templates.FS, args[0], dir, name)
	list := func(title string, files []string) {
		if len(files) > 0 {
			fmt.Fprintf(w, "%s：\n  %s\n", title, strings.Join(files, "\n  "))
		}
	}
	list("新增", r.Created)
	list("已有，沒動", r.Kept)
	if err != nil {
		return 2, err
	}
	fmt.Fprintf(w, "\n接下來：\n%s", r.Next)
	return 0, nil
}

// repoRoot 回傳目前目錄，它不是 repo 根目錄就報錯：範本的路徑是從根目錄算的。
func repoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	root, err := project.Root(cwd)
	if err != nil {
		return "", err
	}
	here, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return "", err
	}
	if here != root {
		return "", errors.New("要在 git repo 的根目錄跑：" + root)
	}
	return root, nil
}
