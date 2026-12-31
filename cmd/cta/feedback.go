package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cta/internal/feedback"
	"cta/internal/project"
)

// maxFeedback 擋下整段貼上的輸出：意見要短，而且輸出裡可能有不該留的東西。
const maxFeedback = 500

const feedbackHint = `哪裡繞、哪個限制礙事、缺什麼資訊：cta feedback "一句話"。沒有就不用寫。`

func runFeedback(args []string, w io.Writer, now time.Time) (int, error) {
	fs := flag.NewFlagSet("feedback", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	from := fs.String("from", "", "哪個模型寫的")
	if err := fs.Parse(args); err != nil {
		return 2, nil // flag 已經印過原因
	}
	if fs.NArg() == 0 {
		return listFeedback(w)
	}
	text := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if n := len([]rune(text)); n == 0 || n > maxFeedback {
		return 2, fmt.Errorf("意見要有內容，最多 %d 個字", maxFeedback)
	}
	if err := feedback.Add(feedback.Note{At: now, Project: projectName(), From: *from, Text: text}); err != nil {
		return 2, err
	}
	fmt.Fprintln(w, "記下了，只存在這台機器。")
	return 0, nil
}

func listFeedback(w io.Writer) (int, error) {
	notes, err := feedback.List()
	if err != nil {
		return 2, err
	}
	if len(notes) == 0 {
		fmt.Fprintln(w, "還沒有意見。")
	}
	for _, n := range notes {
		who := n.Project
		if n.From != "" {
			who += "，" + n.From
		}
		fmt.Fprintf(w, "%s（%s）%s\n", n.At.Format("2006-01-02"), who, n.Text)
	}
	return 0, nil
}

// projectName 優先用設定檔的名稱，因為 worktree 的資料夾名認不出是哪個專案。
func projectName() string {
	root, err := project.Root(".")
	if err != nil {
		root, err = os.Getwd()
	}
	if err != nil {
		return "未知"
	}
	if cfg, err := project.Load(filepath.Join(root, project.ConfigName)); err == nil {
		return cfg.Name
	}
	return filepath.Base(root)
}
