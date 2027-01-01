package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const twoSteps = `name: demo
image: none
steps:
  - {name: 甲, run: 全部甲, related: '只查 "$@"'}
  - {name: 乙, run: 全部乙}
`

// stepFixture 的假 docker 把每項檢查的指令記到 ran，乙的結束碼看 fail 在不在。
func stepFixture(t *testing.T) (f *fixture, ran func() string) {
	f = newFixture(t)
	log, fail := filepath.Join(f.bin, "ran"), filepath.Join(f.bin, "fail")
	// 參數最後是 sh -c 的腳本、$0 和檔名
	f.docker(`while [ "$1" != -c ]; do shift; done; shift
line=$1; shift 2
for a; do line="$line[$a]"; done
printf '%s\n' "$line" >> ` + log + ` # 各項同時跑，一次寫完才不會交錯
! [ -e ` + fail + ` ]`)
	f.write("cta.yaml", twoSteps)
	f.write("old", "x")
	f.write("gone", "x")
	f.commit()
	return f, func() string {
		t.Helper()
		b, _ := os.ReadFile(log) // 沒跑過就沒有檔案
		if err := os.WriteFile(log, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func both(ran string) bool {
	return strings.Contains(ran, "全部甲\n") && strings.Contains(ran, "全部乙\n")
}

// 內容一樣而且全過才能省，其他情況都要真的跑。
func TestSameContentRunsOnce(t *testing.T) {
	f, ran := stepFixture(t)
	fail := filepath.Join(f.bin, "fail")
	expect := func(what string, code int, want bool, args ...string) {
		t.Helper()
		f.cta(code, append([]string{"check"}, args...)...)
		if got := ran(); both(got) != want || !want && got != "" {
			t.Errorf("%s：跑了 %q", what, got)
		}
	}
	if err := os.WriteFile(fail, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	expect("第一次", 1, true)
	expect("上次沒過", 1, true)
	if err := os.Remove(fail); err != nil {
		t.Fatal(err)
	}
	expect("這次過了", 0, true)
	expect("內容一樣", 0, false)
	expect("指定重跑", 0, true, "-again")
	expect("指定設定檔", 0, true, "-config", "cta.yaml")
	f.write("old", "y")
	expect("改了內容", 0, true)
	f.commit()
	expect("只是 commit", 0, false)
}

func TestPartialCheck(t *testing.T) {
	f, ran := stepFixture(t)
	f.git("branch", "before")
	expect := func(want string, args ...string) {
		t.Helper()
		f.cta(0, append([]string{"check"}, args...)...)
		if got := ran(); got != want {
			t.Errorf("check %v 跑了 %q，要 %q", args, got, want)
		}
	}
	expect("全部乙\n", "乙")

	f.write("committed", "x")
	f.commit()
	f.write("old", "y")
	f.write("new file", "x")
	if err := os.Remove(filepath.Join(f.root, "gone")); err != nil {
		t.Fatal(err)
	}
	expect("只查 \"$@\"[old][new file]\n", "-since", "HEAD")
	expect("只查 \"$@\"[committed][old][new file]\n", "-since", "before", "甲")

	// 只跑一部分不能當成檢查過
	f.commit()
	if msg := f.cta(2, "report"); !strings.Contains(msg, "還沒檢查過") {
		t.Error(msg)
	}
	f.cta(0, "check")
	if got := ran(); !both(got) {
		t.Errorf("完整檢查被省掉了：%q", got)
	}
}

func TestPartialCheckMistakes(t *testing.T) {
	f, ran := stepFixture(t)
	for want, args := range map[string][]string{
		"有的是：甲、乙":     {"丙"},
		"沒有設 related": {"-since", "HEAD", "乙"},
		"沒有改過或新增的檔案":  {"-since", "HEAD"},
		"不存在的分支":      {"-since", "不存在的分支"},
	} {
		if msg := f.cta(2, append([]string{"check"}, args...)...); !strings.Contains(msg, want) {
			t.Errorf("%v 該提到 %q，實得 %s", args, want, msg)
		}
	}
	if got := ran(); got != "" {
		t.Errorf("不該跑：%q", got)
	}
}
