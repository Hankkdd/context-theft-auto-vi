package check

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"cta/internal/project"
)

func lines(s ...string) []string { return s }

func TestCompare(t *testing.T) {
	const (
		run    = "cmd/a/main.go: Function 'run' has too many statements (56 > 40) (funlen)"
		model  = "cmd/a/model.go: Function 'runModel' has too many statements (51 > 40) (funlen)"
		read   = "internal/q/codex.go: Function 'readCodex' is too long (61 > 60) (funlen)"
		module = "module example.org/yaml/v3"
		long   = "f.go: Function 'run' is too long (63 > 60)"
	)
	for name, c := range map[string]struct {
		accepted, out, fresh, stale []string
	}{
		"移行和縮短都算舊問題": {
			accepted: lines(run, module),
			out:      lines("cmd/a/main.go:99:6: Function 'run' has too many statements (55 > 40) (funlen)", module),
		},
		"舊問題少一個、新的多一個，總數不變仍擋下": {
			accepted: lines(run, model, read, module),
			out: lines(
				"cmd/a/main.go:99:6: Function 'run' has too many statements (55 > 40) (funlen)",
				"cmd/a/model.go:12:6: Function 'runModel' has too many statements (52 > 40) (funlen)",
				"internal/q/codex.go:10:6: Function 'newReader' is too long (61 > 60) (funlen)",
				module, "module example.org/new",
			),
			fresh: lines(
				"cmd/a/model.go:12:6: Function 'runModel' has too many statements (52 > 40) (funlen)",
				"internal/q/codex.go:10:6: Function 'newReader' is too long (61 > 60) (funlen)",
				"module example.org/new",
			),
			stale: lines(model, read),
		},
		"數字變大":  {accepted: lines(long), out: lines("f.go: Function 'run' is too long (64 > 60)"), fresh: lines("f.go: Function 'run' is too long (64 > 60)"), stale: lines(long)},
		"數字變小":  {accepted: lines(long), out: lines("f.go: Function 'run' is too long (61 > 60)")},
		"位數變多":  {accepted: lines("a 有 99 行"), out: lines("a 有 100 行"), fresh: lines("a 有 100 行"), stale: lines("a 有 99 行")},
		"任一數字大": {accepted: lines("x 5 10"), out: lines("x 4 11"), fresh: lines("x 4 11"), stale: lines("x 5 10")},
		"同一個鍵比數量": {
			accepted: lines(long),
			out:      lines("f.go:1:1: Function 'run' is too long (50 > 60)", long),
			fresh:    lines("f.go:1:1: Function 'run' is too long (50 > 60)"),
		},
		"配對不能被順序卡住": {accepted: lines("x 5 1", "x 9 9"), out: lines("x 4 1", "x 5 2")},
		"行段位置不算": {
			accepted: lines("a.go:3:1: 3-20 lines are duplicate of `b.go:5-22` (dupl)"),
			out:      lines("a.go:30:1: 30-47 lines are duplicate of `b.go:105-122` (dupl)", "", "  "),
		},
		"沒有欄號的行號": {
			accepted: lines("a.go:3: 3-53 lines are duplicate of `a.go:55-105` (dupl)", "b.go:7:"),
			out:      lines("a.go:90: 90-140 lines are duplicate of `a.go:155-205` (dupl)", "b.go:70:"),
		},
		"行首的行段":     {accepted: lines("1-5 重複"), out: lines("101-105 重複")},
		"名稱裡的數字不替換": {accepted: lines("module a/v3 x_9"), out: lines("module a/v2 x_9"), fresh: lines("module a/v2 x_9"), stale: lines("module a/v3 x_9")},
		"縮排不影響":     {accepted: lines(long), out: lines("   " + long + "  \r")},
		"沒有輸出":      {accepted: lines(long), stale: lines(long)},
	} {
		t.Run(name, func(t *testing.T) {
			out := strings.Join(c.out, "\n")
			fresh, stale := compare(c.accepted, out)
			if !slices.Equal(fresh, c.fresh) || !slices.Equal(stale, c.stale) {
				t.Errorf("新的 %q\n該是 %q\n過期 %q\n該是 %q", fresh, c.fresh, stale, c.stale)
			}
			// 照訊息說的把印出來的行貼進基準就要能過
			if again, _ := compare(append(slices.Clone(c.accepted), fresh...), out); again != nil {
				t.Errorf("貼進基準後還有 %q", again)
			}
		})
	}
}

func TestRunBaseline(t *testing.T) {
	var output string
	var fail error
	run := func(_ context.Context, out io.Writer, _ string) error {
		fmt.Fprint(out, output)
		return fail
	}
	s := step("債", "", "")
	s.Baseline, s.Accepted = "base.txt", lines("舊的 (9 > 1)", "修掉了")
	check := func(want int) string {
		t.Helper()
		var w bytes.Buffer
		if got := Run(t.Context(), []project.Step{s}, run, &w, t.TempDir()); got != want {
			t.Fatalf("失敗 %d 項，該是 %d：\n%s", got, want, &w)
		}
		return w.String()
	}

	output = "舊的 (8 > 1)\n"
	if got := check(0); !strings.Contains(got, "base.txt 有 1 行") || !strings.Contains(got, "修掉了") {
		t.Errorf("該提醒刪掉過期的行：\n%s", got)
	}

	// 新問題再多也全部印出來
	output = strings.Repeat("新的\n", maxLines+1)
	if got := check(1); strings.Count(got, "    新的\n") != maxLines+1 || !strings.Contains(got, "貼進 base.txt") || strings.Contains(got, "修掉了") {
		t.Errorf("失敗訊息不對：\n%s", got)
	}

	output, fail = "工具壞了\n", errors.New("exit status 3")
	if got := check(1); !strings.Contains(got, "exit status 3") || strings.Contains(got, "基準") {
		t.Errorf("指令失敗要照原本的方式處理：\n%s", got)
	}
}
