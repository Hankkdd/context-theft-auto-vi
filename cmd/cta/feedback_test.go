package main

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestFeedback(t *testing.T) {
	newFixture(t)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	call := func(want int, args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if code, err := runFeedback(args, &out, now); code != want {
			t.Fatalf("%q 結束碼 %d，要 %d：%v", args, code, want, err)
		}
		return out.String()
	}
	if got := call(0); !strings.Contains(got, "還沒有意見") {
		t.Error(got)
	}
	call(2, "  ")
	call(2, strings.Repeat("字", maxFeedback+1))
	call(0, "-from", "某模型", "說明檔", "第二段\n看不懂")
	call(0, "沒寫是誰")
	want := "2026-01-02（demo，某模型）說明檔 第二段\n看不懂\n2026-01-02（demo）沒寫是誰\n"
	if got := call(0); got != want {
		t.Errorf("列出的內容不對：%q", got)
	}
}
