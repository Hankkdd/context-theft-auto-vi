package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"cta/internal/project"
)

func step(name, forbid, show string) project.Step {
	s := project.Step{Name: name, Run: name, Timeout: time.Minute}
	if forbid != "" {
		s.Forbid.Regexp = regexp.MustCompile(forbid)
	}
	if show != "" {
		s.Show.Regexp = regexp.MustCompile(show)
	}
	return s
}

func TestRun(t *testing.T) {
	outputs := map[string]string{"好": "細節\n", "跳過": "ok\n--- SKIP: TestDB\n", "壞": "雜訊\n--- FAIL: TestX\n"}
	run := func(_ context.Context, out io.Writer, cmd string) error {
		fmt.Fprint(out, outputs[cmd])
		if cmd == "壞" {
			return errors.New("exit status 1")
		}
		return nil
	}
	steps := []project.Step{step("好", "SKIP", ""), step("跳過", "SKIP", ""), step("壞", "SKIP", "FAIL")}
	var w bytes.Buffer
	dir := t.TempDir()
	if Run(context.Background(), steps, run, &w, dir) != 2 {
		t.Error("失敗項數不對")
	}
	for _, want := range []string{"✓ 好", "✗ 跳過", "--- SKIP: TestDB", "✗ 壞", "exit status 1", "--- FAIL: TestX", "3 項裡有 2 項失敗"} {
		if !strings.Contains(w.String(), want) {
			t.Errorf("缺 %q：\n%s", want, &w)
		}
	}
	for _, no := range []string{"細節", "雜訊"} {
		if strings.Contains(w.String(), no) {
			t.Errorf("不該印出 %q：\n%s", no, &w)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "3.log")); err != nil || string(b) != outputs["壞"] {
		t.Errorf("完整輸出不對：%q, %v", b, err)
	}

	w.Reset()
	if Run(context.Background(), steps[:1], run, &w, dir) != 0 {
		t.Errorf("該全過：\n%s", &w)
	}
}

func TestRunTimeout(t *testing.T) {
	s := step("卡住", "", "")
	s.Timeout = 10 * time.Millisecond
	var w bytes.Buffer
	run := func(ctx context.Context, _ io.Writer, _ string) error {
		<-ctx.Done()
		return context.Cause(ctx)
	}
	if Run(context.Background(), []project.Step{s}, run, &w, t.TempDir()) == 0 || !strings.Contains(w.String(), "還沒跑完") {
		t.Errorf("卡住的檢查該算失敗並說明原因：\n%s", &w)
	}
}
