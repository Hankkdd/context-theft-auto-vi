package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cta/internal/project"
)

func TestInit(t *testing.T) {
	for _, template := range []string{"go", "node"} {
		t.Run(template, func(t *testing.T) {
			f := newFixture(t)
			if err := os.Remove(filepath.Join(f.root, "cta.yaml")); err != nil {
				t.Fatal(err)
			}
			f.write("AGENTS.md", "原本的說明\n")
			f.cta(0, "init", template)

			if b, err := os.ReadFile(filepath.Join(f.root, "AGENTS.md")); err != nil || string(b) != "原本的說明\n" {
				t.Errorf("已有的檔案被改了：%q, %v", b, err)
			}
			cfg, err := project.Load(filepath.Join(f.root, "cta.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			if err := cfg.LoadBaselines(f.root); err != nil {
				t.Error(err)
			}
			if want, _ := filepath.Abs(f.root); cfg.Name == "" || !strings.HasSuffix(strings.ToLower(want), cfg.Name) {
				t.Errorf("名稱沒換成資料夾名：%q", cfg.Name)
			}
			err = filepath.WalkDir(f.root, func(p string, d os.DirEntry, err error) error {
				if err != nil || d.Name() == ".git" {
					return filepath.SkipDir
				}
				if strings.Contains(p, "{{") || strings.HasSuffix(p, ".tmpl") || d.Name() == "_next.txt" {
					t.Errorf("不該出現 %s", p)
				}
				if !d.IsDir() {
					if b, err := os.ReadFile(p); err != nil || strings.Contains(string(b), "{{name}}") {
						t.Errorf("%s 沒替換完：%v", p, err)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInitRejects(t *testing.T) {
	f := newFixture(t)
	for _, args := range [][]string{{"init"}, {"init", "沒有"}} {
		if _, err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "go、node") {
			t.Errorf("%v 該列出範本：%v", args, err)
		}
		f.cta(2, args...)
	}
	if err := os.Mkdir(filepath.Join(f.root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(f.root, "sub"))
	f.cta(2, "init", "go")
}
