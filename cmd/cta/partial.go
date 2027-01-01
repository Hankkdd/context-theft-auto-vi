package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"cta/internal/project"
	"cta/internal/record"
)

// partial 說明這次只檢查一部分。空的代表全部都查。
type partial struct {
	since string   // 只查和這個 commit 之後的改動有關的
	names []string // 只查這幾項
}

func (p partial) empty() bool { return p.since == "" && len(p.names) == 0 }

// prepare 在排隊之前把 cfg 換成這次要跑的檢查。done 代表不用跑了；fresh 是一定要跑。
func (p partial) prepare(cfg *project.Config, root string, fresh bool) (done bool, err error) {
	if err := cfg.LoadBaselines(root); err != nil {
		return false, err
	}
	if p.empty() {
		if fresh {
			return false, nil
		}
		return passedBefore(root, len(cfg.Steps), os.Stdout)
	}
	if cfg.Steps, err = p.pick(cfg.Steps); err != nil {
		return false, err
	}
	_, err = p.files(root) // 沒東西可查就不用排隊了
	return false, err
}

// pick 選出這次要跑的檢查。
func (p partial) pick(steps []project.Step) ([]project.Step, error) {
	for _, name := range p.names {
		if !slices.ContainsFunc(steps, func(s project.Step) bool { return s.Name == name }) {
			return nil, fmt.Errorf("沒有 %q 這項檢查，有的是：%s", name, stepNames(steps))
		}
	}
	var picked []project.Step
	for _, s := range steps {
		if len(p.names) > 0 && !slices.Contains(p.names, s.Name) {
			continue
		}
		if p.since != "" {
			if s.Related == "" {
				continue
			}
			s.Run = s.Related
		}
		picked = append(picked, s)
	}
	if len(picked) == 0 {
		return nil, errors.New("選到的檢查都沒有設 related，不知道怎麼只跑相關的")
	}
	return picked, nil
}

// files 是要交給檢查的檔名。不是 -since 就沒有。
func (p partial) files(root string) ([]string, error) {
	if p.since == "" {
		return nil, nil
	}
	files, err := project.Changed(root, p.since)
	if err == nil && len(files) == 0 {
		err = fmt.Errorf("和 %s 比沒有改過或新增的檔案", p.since)
	}
	return files, err
}

func stepNames(steps []project.Step) string {
	var names []string
	for _, s := range steps {
		names = append(names, s.Name)
	}
	return strings.Join(names, "、")
}

// passedBefore 看同樣的內容是不是已經全過。沒過的不算：可能是偶發的，要能重跑。
func passedBefore(root string, steps int, w io.Writer) (bool, error) {
	tree, err := project.Tree(root)
	if err != nil {
		return false, err
	}
	r, found, err := record.Load(tree)
	if err != nil || !found || r.Passed < steps {
		return false, err
	}
	fmt.Fprintf(w, "%d 項全過（內容和 %s 那次一樣，直接用那次的結果；要重跑加 -again）\n",
		r.Steps, r.At.In(time.Local).Format("01-02 15:04"))
	return true, nil
}
