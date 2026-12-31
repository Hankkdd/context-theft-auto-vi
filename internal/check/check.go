// Package check 同時跑各項檢查，並整理出人和 agent 都好讀的結果。
package check

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"cta/internal/project"
)

// maxLines 是失敗時最多印幾行，完整輸出另外存檔。
const maxLines = 60

// Runner 執行一行 shell 指令，輸出寫到 out。
type Runner func(ctx context.Context, out io.Writer, command string) error

// Run 跑完全部檢查，不會因為一項失敗就停。回傳失敗幾項。
// 有失敗時，完整輸出留在 logDir。
func Run(ctx context.Context, steps []project.Step, run Runner, w io.Writer, logDir string) (failed int) {
	var mu sync.Mutex // 一項的結果一次印完，不和其他項混在一起
	var wg sync.WaitGroup
	for i, s := range steps {
		wg.Go(func() {
			start := time.Now()
			var out bytes.Buffer
			problem := runOne(ctx, s, run, &out)
			var fresh, stale []string
			if problem == "" && s.Baseline != "" {
				if fresh, stale = compare(s.Accepted, out.String()); len(fresh) > 0 {
					problem = fmt.Sprintf("%d 個基準以外的問題", len(fresh))
				}
			}
			took := time.Since(start).Round(100 * time.Millisecond)

			mu.Lock()
			defer mu.Unlock()
			if problem == "" {
				fmt.Fprintf(w, "✓ %s（%s）\n", s.Name, took)
				printStale(w, s.Baseline, stale)
				return
			}
			failed++
			fmt.Fprintf(w, "✗ %s（%s）：%s\n", s.Name, took, problem)
			if len(fresh) > 0 {
				printFresh(w, s.Baseline, fresh)
			} else {
				for _, line := range excerpt(s, out.String()) {
					fmt.Fprintf(w, "    %s\n", line)
				}
			}
			log := filepath.Join(logDir, fmt.Sprintf("%d.log", i+1))
			if err := os.WriteFile(log, out.Bytes(), 0o600); err != nil {
				fmt.Fprintf(w, "    完整輸出存不了：%v\n", err)
				return
			}
			fmt.Fprintf(w, "    完整輸出：%s\n", log)
		})
	}
	wg.Wait()
	if failed > 0 {
		fmt.Fprintf(w, "沒過：%d 項裡有 %d 項失敗\n", len(steps), failed)
		return failed
	}
	fmt.Fprintf(w, "%d 項全過\n", len(steps))
	return 0
}

// runOne 回傳哪裡不對，空字串代表通過。
func runOne(ctx context.Context, s project.Step, run Runner, out *bytes.Buffer) string {
	ctx, cancel := context.WithTimeoutCause(ctx, s.Timeout, fmt.Errorf("超過 %s 還沒跑完", s.Timeout))
	defer cancel()
	if err := run(ctx, out, s.Run); err != nil {
		return err.Error()
	}
	if s.Forbid.Regexp != nil {
		if n := len(matching(s.Forbid, out.String())); n > 0 {
			return fmt.Sprintf("指令有過，但有 %d 行不該出現的輸出", n)
		}
	}
	return ""
}

// printFresh 不截斷：舊專案第一次套用時，要靠這裡印的行建基準。
func printFresh(w io.Writer, baseline string, fresh []string) {
	for _, line := range fresh {
		fmt.Fprintf(w, "    %s\n", line)
	}
	fmt.Fprintf(w, "    先修掉。確定要留，才把上面的問題原樣貼進 %s，並在 PR 說明原因。\n", baseline)
}

func printStale(w io.Writer, baseline string, stale []string) {
	if len(stale) == 0 {
		return
	}
	fmt.Fprintf(w, "    %s 有 %d 行已經對不到問題，請刪掉：\n", baseline, len(stale))
	for _, line := range stale[:min(len(stale), maxLines)] {
		fmt.Fprintf(w, "      %s\n", line)
	}
	if len(stale) > maxLines {
		fmt.Fprintf(w, "      另有 %d 行\n", len(stale)-maxLines)
	}
}

func excerpt(s project.Step, out string) []string {
	var lines []string
	for _, re := range []project.Regexp{s.Forbid, s.Show} {
		if re.Regexp != nil {
			lines = append(lines, matching(re, out)...)
		}
	}
	if len(lines) > 0 {
		return lines[:min(len(lines), maxLines)]
	}
	lines = strings.Split(strings.TrimRight(out, "\n"), "\n")
	return lines[max(0, len(lines)-maxLines):]
}

func matching(re project.Regexp, out string) []string {
	var got []string
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		if re.MatchString(line) {
			got = append(got, line)
		}
	}
	return got
}
