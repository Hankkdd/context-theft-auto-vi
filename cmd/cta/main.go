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
  cta check             跑專案的全部檢查
  cta run -- <指令...>  在同樣的隔離環境裡試跑一個指令
  cta queue [-share] -- <指令...>  和 check 排同一個隊伍，輪到才在主機上跑；-share 可以兩件一起跑
  cta limit -- <指令...>  不排隊，直接在主機上跑，只限制能用的核心
  cta report            把 HEAD 的檢查結果貼到 GitHub 的 commit 上
  cta model [-config 檔案] [工作類型]  選派工帳號、模型和強度，或列出本機額度
  cta init <範本>       把範本套到目前的 git repo，已有的檔案不動
  cta feedback [-from 模型] ["一句話"]  記下哪裡繞、哪個限制礙事、缺什麼資訊；不給內容就列出來

check 和 run 用專案根目錄的 cta.yaml，-config 可以指定別的檔案。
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
func runInBox(ctx context.Context, name string, args []string) (code int, err error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	config := fs.String("config", "", "設定檔位置")
	if err := fs.Parse(args); err != nil {
		return 2, nil // flag 已經印過原因
	}
	if (name == "run") != (fs.NArg() > 0) {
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
		if err := cfg.LoadBaselines(root); err != nil {
			return 2, err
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
	b, err := box.Open(ctx, cfg, root, cpus)
	if err != nil {
		return 2, err
	}
	var result *record.Result
	// 比收尾的 defer 早註冊、晚執行：收尾失敗算沒辦法檢查，那次不記
	defer func() {
		if result == nil || code > 1 {
			return
		}
		if e := record.Save(b.Tree, *result); e != nil {
			fmt.Fprintln(os.Stderr, "cta: 結果沒記下來，cta report 用不到這次:", e)
		}
	}()
	defer func() {
		if e := b.Close(); e != nil {
			code, err = max(code, 2), errors.Join(err, e)
		}
	}()

	if name == "run" {
		return try(ctx, b, fs.Args())
	}
	result, err = checkAll(ctx, b, cfg)
	if err != nil {
		return 2, err
	}
	if result.Passed < result.Steps {
		code = 1
	}
	// 指定別的設定檔時，跑的不一定是專案的全部檢查，結果不能代表這份內容
	if *config != "" {
		result = nil
		fmt.Println("用了 -config，這次結果不記錄")
	}
	return code, nil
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

// checkAll 跑全部檢查。有失敗的才留下完整輸出。
func checkAll(ctx context.Context, b *box.Box, cfg *project.Config) (*record.Result, error) {
	logs, err := os.MkdirTemp("", "cta-log-"+cfg.Name+"-")
	if err != nil {
		return nil, err
	}
	shell := func(ctx context.Context, out io.Writer, command string) error {
		return b.Run(ctx, nil, out, "sh", "-c", command)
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
