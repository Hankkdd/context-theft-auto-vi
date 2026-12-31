package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// fixture 是一個暫存專案，PATH 前面放假的 docker 和 gh。
type fixture struct {
	t         *testing.T
	root, bin string
	ghArgs    string
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, root: t.TempDir(), bin: t.TempDir()}
	f.ghArgs = filepath.Join(t.TempDir(), "gh-args")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	isolateQueue(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "test")
		t.Setenv("GIT_"+who+"_EMAIL", "test@example.invalid")
	}
	t.Setenv("PATH", f.bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	f.docker("exit 0")
	f.script("gh", `printf '%s\n' "$@" > `+f.ghArgs)
	f.write("cta.yaml", "name: demo\nimage: none\nsteps:\n  - {name: 甲, run: 'true'}\n")
	f.git("init", "-q")
	t.Chdir(f.root)
	return f
}

func (f *fixture) script(name, body string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) docker(step string) {
	f.script("docker", `[ "$1" = run ] || exit 0`+"\n"+step)
}

func (f *fixture) write(name, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", f.root}, args...)...).CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) commit() {
	f.git("add", "-A")
	f.git("commit", "-qm", "c")
}

func (f *fixture) cta(want int, args ...string) string {
	f.t.Helper()
	code, err := run(context.Background(), args)
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	if code != want {
		f.t.Fatalf("cta %v 結束碼 %d，該是 %d：%s", args, code, want, msg)
	}
	return msg
}

func (f *fixture) sent() string {
	b, _ := os.ReadFile(f.ghArgs)
	return string(b)
}

func TestCheckThenReport(t *testing.T) {
	for _, c := range []struct {
		step, state, summary string
		code                 int
	}{
		{"exit 0", "success", "1 項全過", 0},
		{"exit 1", "failure", "1 項裡有 1 項失敗", 1},
	} {
		t.Run(c.state, func(t *testing.T) {
			f := newFixture(t)
			f.docker(c.step)
			f.git("remote", "add", "origin", "git@github.com:example/demo.git")
			f.cta(c.code, "check")
			f.commit()
			f.cta(c.code, "report")

			args := strings.Split(strings.TrimSpace(f.sent()), "\n")
			got := strings.Join(args, "\n")
			want := strings.Join([]string{"api", "--hostname", "github.com", "--silent", "--method", "POST",
				"repos/example/demo/statuses/" + f.git("rev-parse", "HEAD"),
				"-f", "state=" + c.state, "-f", "context=cta check", "-f", "description=" + c.summary}, "\n")
			if !strings.HasPrefix(got, want) {
				t.Errorf("送出的參數不對：\n%s\n該是：\n%s", got, want)
			}
			if d := strings.TrimPrefix(args[len(args)-1], "description="); utf8.RuneCountInString(d) > 140 {
				t.Errorf("description 超過 GitHub 上限：%s", d)
			}
		})
	}
}

// 檢查途中工作目錄被改：紀錄屬於被檢查的那份，不屬於改完的。
func TestRecordFollowsSnapshot(t *testing.T) {
	f := newFixture(t)
	f.git("remote", "add", "origin", "https://github.com/example/demo.git")
	f.commit()
	f.docker("echo changed > " + filepath.Join(f.root, "late"))
	f.cta(0, "check")

	f.cta(0, "report") // HEAD 是檢查前的內容
	f.commit()         // 連 late 一起 commit
	if msg := f.cta(2, "report"); !strings.Contains(msg, "還沒檢查過") {
		t.Error(msg)
	}
}

func TestNotRecorded(t *testing.T) {
	f := newFixture(t)
	f.write("other.yaml", "name: demo\nimage: none\nsteps:\n  - {name: 乙, run: 'true'}\n")
	f.commit()
	f.cta(0, "run", "--", "true")
	f.cta(0, "check", "-config", "other.yaml")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code, _ := run(ctx, []string{"check"}); code != 2 {
		t.Errorf("中斷的結束碼是 %d", code)
	}
	f.write("cta.yaml", "name: demo\n")
	f.commit()
	f.cta(2, "check")

	if msg := f.cta(2, "report"); !strings.Contains(msg, "還沒檢查過") {
		t.Error(msg)
	}
	f.git("checkout", "-q", "HEAD~1")
	f.cta(2, "report")
	if f.sent() != "" {
		t.Error("沒紀錄卻送出了：" + f.sent())
	}
}

func TestReportExplainsWhyNot(t *testing.T) {
	f := newFixture(t)
	f.cta(0, "check")
	f.commit()
	expect := func(want string) {
		t.Helper()
		if msg := f.cta(2, "report"); !strings.Contains(msg, want) {
			t.Errorf("該提到 %q，實得 %s", want, msg)
		}
	}
	expect("git remote add")
	f.git("remote", "add", "origin", "https://example.com/demo.git")
	expect("不是 github.com")
	f.git("remote", "set-url", "origin", "https://github.com/example/demo.git")
	f.script("gh", "echo 'gh: No commit found for SHA: x (HTTP 422)' >&2; exit 1")
	expect("先 git push")
	f.script("gh", "echo 'gh: Bad credentials (HTTP 401)' >&2; exit 1")
	expect("Bad credentials")

	// PATH 裡只留 git，模擬沒裝 gh
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	only := t.TempDir()
	if err := os.Symlink(gitPath, filepath.Join(only, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", only)
	expect("找不到 gh")
}

func TestReportUsesPushRemote(t *testing.T) {
	f := newFixture(t)
	f.cta(0, "check")
	f.commit()
	f.git("remote", "add", "origin", "https://github.com/example/upstream.git")
	f.git("remote", "add", "fork", "https://github.com/example/fork.git")
	f.git("config", "remote.pushDefault", "fork")
	var out bytes.Buffer
	if code, err := report(context.Background(), &out); code != 0 || !strings.Contains(out.String(), "example/fork") {
		t.Errorf("%d %v %s", code, err, &out)
	}
}
