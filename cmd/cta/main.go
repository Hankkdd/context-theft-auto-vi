// cta 用同一個指令檢查每個專案，過程連不到外部網站和這台主機上的服務。
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"cta/internal/box"
	"cta/internal/check"
	"cta/internal/github"
	"cta/internal/project"
	"cta/internal/record"
)

const usage = `用法：
  cta check [-again]    跑專案的全部檢查；同樣的內容已經全過就直接用那次的結果，-again 照樣重跑
  cta check <項目...>   只跑這幾項，例如上次沒過的
  cta check -since <commit> [項目...]  只查和那之後的改動有關的，還沒 commit 的用 -since HEAD
  cta run -- <指令...>  在同樣的隔離環境裡試跑一個指令
  cta queue [-share] -- <指令...>  和 check 排同一個隊伍，輪到才在主機上跑；-share 可以兩件一起跑
  cta queue status      列出現在誰在跑、誰在等
  cta limit -- <指令...>  不排隊，直接在主機上跑，只限制能用的核心
  cta report            把 HEAD 的檢查結果貼到 GitHub 的 commit 上
  cta model [-config 檔案] [工作類型]  選派工帳號、模型和強度，或列出本機額度
  cta init <範本>       把範本套到目前的 git repo，已有的檔案不動
  cta feedback [-from 模型] ["一句話"]  記下哪裡繞、哪個限制礙事、缺什麼資訊；不給內容就列出來

check 和 run 用專案根目錄的 cta.yaml，-config 可以指定別的檔案。
只跑一部分的結果不記錄，交付前還是要有一次完整的 cta check。
check 會自動排隊：同一個使用者的重工作一次只跑一件。
檔案是複本，在裡面改的東西不會回到專案。
model 用個人設定目錄下的 cta/models.yaml，任何目錄都能跑。
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := run(ctx, os.Args[1:])
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cta:", err)
	}
	os.Exit(code)
}

// run 回傳結束碼：0 通過，1 檢查沒過，2 沒辦法檢查或沒辦法回報。試跑時照指令自己的結束碼。
func run(ctx context.Context, args []string) (int, error) {
	if len(args) == 0 {
		return 2, errors.New(usage)
	}
	switch name, rest := args[0], args[1:]; {
	case name == "model":
		return runModel(rest, os.Stdout, os.Stderr, time.Now())
	case name == "init":
		return runInit(rest, os.Stdout)
	case name == "feedback":
		return runFeedback(rest, os.Stdout, time.Now())
	case name == "queue" && len(rest) == 1 && rest[0] == "status":
		return showQueue(ctx, os.Stdout)
	case name == "queue":
		return runQueue(ctx, rest, os.Stderr)
	case name == "limit":
		return runLimit(rest)
	case name == "report" && len(rest) == 0:
		return report(ctx, os.Stdout)
	case name == "check" || name == "run":
		return runInBox(ctx, name, rest)
	}
	return 2, errors.New(usage)
}

// runInBox 開好隔離環境，再跑全部檢查（check）或使用者給的指令（run）。
func runInBox(ctx context.Context, name string, args []string) (int, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	config := fs.String("config", "", "設定檔位置")
	var part partial
	var again bool
	if name == "check" {
		fs.StringVar(&part.since, "since", "", "只查和這個 commit 之後的改動有關的")
		fs.BoolVar(&again, "again", false, "同樣的內容已經全過也重跑")
	}
	if err := fs.Parse(args); err != nil {
		return 2, nil // flag 已經印過原因
	}
	if name == "run" && fs.NArg() == 0 {
		return 2, errors.New(usage)
	}

	root, err := project.Root(".")
	if err != nil {
		return 2, err
	}
	cfg, err := project.Load(cmp.Or(*config, filepath.Join(root, project.ConfigName)))
	if err != nil {
		return 2, err
	}
	if name == "check" {
		part.names = fs.Args()
		if done, err := part.prepare(cfg, root, again || *config != ""); err != nil {
			return 2, err
		} else if done {
			return 0, nil
		}
	}
	cpus, err := loadCPUs()
	if err != nil {
		return 2, err
	}
	// 試跑通常只跑幾個測試，不排隊。排到才複製檔案，等的時候改的也會檢查到
	if name == "check" {
		seat, err := takeSeat(ctx, "cta check", false, os.Stderr)
		if err != nil {
			return 2, err
		}
		// 比收尾的 defer 早註冊、晚執行：容器收完才讓位
		defer func() {
			if e := seat.Release(); e != nil {
				fmt.Fprintln(os.Stderr, "cta: 位子沒有正常讓出:", e)
			}
		}()
	}
	// 排到才算，和複製的檔案一致
	files, err := part.files(root)
	if err != nil {
		return 2, err
	}
	return inBox(ctx, cfg, root, cpus, func(b *box.Box) (int, *record.Result, error) {
		if name == "run" {
			code, err := try(ctx, b, fs.Args())
			return code, nil, err
		}
		result, err := checkAll(ctx, b, cfg, files)
		if err != nil {
			return 2, nil, err
		}
		code := 0
		if result.Passed < result.Steps {
			code = 1
		}
		// 跑的不是專案的全部檢查，結果不能代表這份內容
		switch {
		case !part.empty():
			fmt.Println("只跑了一部分，這次結果不記錄。交付前要再跑一次完整的 cta check")
			return code, nil, nil
		case *config != "":
			fmt.Println("用了 -config，這次結果不記錄")
			return code, nil, nil
		}
		return code, result, nil
	})
}

// inBox 開好環境給 do 用，用完收掉。do 有給結果才記下來。
func inBox(ctx context.Context, cfg *project.Config, root, cpus string, do func(*box.Box) (int, *record.Result, error)) (code int, err error) {
	b, err := box.Open(ctx, cfg, root, cpus)
	if err != nil {
		return 2, err
	}
	code, result, err := do(b)
	// 收尾失敗算沒辦法檢查，那次不記
	if e := b.Close(); e != nil {
		return max(code, 2), errors.Join(err, e)
	}
	if result != nil {
		if e := record.Save(b.Tree, *result); e != nil {
			fmt.Fprintln(os.Stderr, "cta: 結果沒記下來，cta report 用不到這次:", e)
		}
	}
	return code, err
}

// try 試跑一個指令，回傳它自己的結束碼。
func try(ctx context.Context, b *box.Box, command []string) (int, error) {
	err := b.Run(ctx, os.Stdin, os.Stdout, command...)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 2, err
	}
	return 0, nil
}

// checkAll 跑 cfg 裡的檢查，files 是它們的 "$@"。有失敗的才留下完整輸出。
func checkAll(ctx context.Context, b *box.Box, cfg *project.Config, files []string) (*record.Result, error) {
	logs, err := os.MkdirTemp("", "cta-log-"+cfg.Name+"-")
	if err != nil {
		return nil, err
	}
	shell := func(ctx context.Context, out io.Writer, command string) error {
		return b.Run(ctx, nil, out, append([]string{"sh", "-c", command, "sh"}, files...)...)
	}
	start := time.Now()
	failed := check.Run(ctx, cfg.Steps, shell, os.Stdout, logs)
	if ctx.Err() != nil {
		return nil, errors.New("被中斷，這次結果不算")
	}
	if failed == 0 {
		if err := os.Remove(logs); err != nil {
			return nil, err
		}
	}
	return &record.Result{
		Steps: len(cfg.Steps), Passed: len(cfg.Steps) - failed,
		Took: time.Since(start).Round(100 * time.Millisecond), At: start,
	}, nil
}

// report 把 HEAD 那份內容的紀錄設成 GitHub 上的 commit status。
func report(ctx context.Context, w io.Writer) (int, error) {
	root, err := project.Root(".")
	if err != nil {
		return 2, err
	}
	commit, tree, err := project.Head(root)
	if err != nil {
		return 2, err
	}
	r, found, err := record.Load(tree)
	if err != nil {
		return 2, err
	}
	if !found {
		return 2, errors.New("這個版本還沒檢查過，先跑 cta check（檢查後又改過、或只 commit 一部分，也算沒檢查過）")
	}
	url, err := project.PushURL(root)
	if err != nil {
		return 2, err
	}
	repo, err := github.Repo(url)
	if err != nil {
		return 2, err
	}
	passed := r.Passed == r.Steps
	summary := fmt.Sprintf("%d 項全過", r.Steps)
	if !passed {
		summary = fmt.Sprintf("%d 項裡有 %d 項失敗", r.Steps, r.Steps-r.Passed)
	}
	summary += fmt.Sprintf("，花 %s（%s）", r.Took, r.At.Format("2006-01-02 15:04 -0700"))
	if err := github.SetStatus(ctx, repo, commit, passed, summary); err != nil {
		return 2, err
	}
	fmt.Fprintf(w, "已貼到 %s 的 %.7s：%s\n%s\n", repo, commit, summary, feedbackHint)
	if !passed {
		return 1, nil
	}
	return 0, nil
}
