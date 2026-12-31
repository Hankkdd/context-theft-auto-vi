package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// isolateGit 讓測試不受這台機器的 git 設定影響。
func isolateGit(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.invalid")
	}
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// 複本算出的雜湊，要等於同樣內容 commit 後 git 自己算的，而且算的過程不能動到 repo。
func TestSnapshotTreeMatchesCommit(t *testing.T) {
	isolateGit(t)
	link := func(root string) error { return os.Symlink("a", filepath.Join(root, "link")) }
	cases := map[string]func(t *testing.T, root string) error{
		"沒改":      func(*testing.T, string) error { return nil },
		"未追蹤的檔":   func(t *testing.T, root string) error { put(t, root, "new", "x"); return nil },
		"改一個字":    func(t *testing.T, root string) error { put(t, root, "a", "hellO\n"); return nil },
		"執行權限":    func(_ *testing.T, root string) error { return os.Chmod(filepath.Join(root, "a"), 0o755) },
		"符號連結":    func(_ *testing.T, root string) error { return link(root) },
		"被忽略的檔":   func(t *testing.T, root string) error { put(t, root, ".env", "x"); return nil },
		"追蹤中但被忽略": func(t *testing.T, root string) error { put(t, root, "forced.log", "改過"); return nil },
		"刪掉已追蹤的檔": func(_ *testing.T, root string) error { return os.Remove(filepath.Join(root, "a")) },
		"版控裡的 CRLF": func(t *testing.T, root string) error {
			run(t, root, "config", "core.autocrlf", "true")
			return nil
		},
		"新檔要轉換行": func(t *testing.T, root string) error {
			put(t, root, ".gitattributes", "* text=auto\n")
			put(t, root, "win", "1\r\n2\r\n")
			return nil
		},
		"info/attributes 的屬性": func(t *testing.T, root string) error {
			put(t, root, ".git/info/attributes", "*.txt text eol=lf\n")
			put(t, root, "b.txt", "1\r\n")
			return nil
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			run(t, root, "init", "-q")
			put(t, root, ".gitignore", ".env\n*.log\n")
			put(t, root, "a", "hello\n")
			put(t, root, "crlf", "1\r\n")
			put(t, root, "forced.log", "進版控")
			run(t, root, "add", "-A")
			run(t, root, "add", "-f", "forced.log")
			run(t, root, "commit", "-qm", "init")
			if err := change(t, root); err != nil {
				t.Fatal(err)
			}

			state := func() string {
				index, err := os.ReadFile(filepath.Join(root, ".git/index"))
				if err != nil {
					t.Fatal(err)
				}
				return string(index) + run(t, root, "count-objects", "-v")
			}
			before := state()
			got, err := Snapshot(root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if state() != before {
				t.Error("算雜湊動到了專案的 repo")
			}
			run(t, root, "add", "-A")
			run(t, root, "commit", "-qm", "change", "--allow-empty")
			if want := run(t, root, "rev-parse", "HEAD^{tree}"); got != want {
				t.Errorf("雜湊不同：%s，git 算的是 %s\n%s", got, want, run(t, root, "ls-tree", "-r", "HEAD"))
			}
		})
	}
}

// 還沒有任何 commit 的新專案、以及 linked worktree 也要算得出來。
func TestSnapshotTreeUnbornAndWorktree(t *testing.T) {
	isolateGit(t)
	root := t.TempDir()
	run(t, root, "init", "-q")
	put(t, root, "a", "x")
	check := func(dir string) {
		t.Helper()
		got, err := Snapshot(dir, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		run(t, dir, "add", "-A")
		run(t, dir, "commit", "-qm", "c")
		if want := run(t, dir, "rev-parse", "HEAD^{tree}"); got != want {
			t.Errorf("雜湊不同：%s，git 算的是 %s", got, want)
		}
	}
	check(root)
	wt := filepath.Join(t.TempDir(), "wt")
	run(t, root, "worktree", "add", "-q", "-b", "other", wt)
	put(t, wt, "b", "y")
	check(wt)
}
