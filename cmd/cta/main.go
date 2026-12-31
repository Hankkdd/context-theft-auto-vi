// cta 用同一個指令檢查每個專案，過程連不到外部網站和這台主機上的服務。
package main

import (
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
  cta report            把 HEAD 的檢查結果貼到 GitHub 的 commit 上
  cta model [-config 檔案] [工作類型]  選派工帳號、模型和強度，或列出本機額度

check 和 run 用專案根目錄的 cta.yaml，-config 可以指定別的檔案。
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
func run(ctx context.Context, args []string) (code int, err error) {
	if len(args) > 0 && args[0] == "model" {
		return runModel(args[1:], os.Stdout, os.Stderr, time.Now())
	}
	if len(args) == 1 && args[0] == "report" {
		return report(ctx, os.Stdout)
	}
	if len(args) == 0 || (args[0] != "check" && args[0] != "run") {
		return 2, errors.New(usage)
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	config := fs.String("config", "", "設定檔位置")
	if err := fs.Parse(args[1:]); err != nil {
		return 2, nil // flag 已經印過原因
	}
	if (args[0] == "run") != (fs.NArg() > 0) {
		return 2, errors.New(usage)
	}

	root, err := project.Root(".")
	if err != nil {
		return 2, err
	}
	// 指定別的設定檔時，跑的不一定是專案的全部檢查，結果不能代表這份內容
	keep := *config == ""
	if *config == "" {
		*config = filepath.Join(root, project.ConfigName)
	}
	cfg, err := project.Load(*config)
	if err != nil {
		return 2, err
	}
	b, err := box.Open(ctx, cfg, root)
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

	if args[0] == "run" {
		err := b.Run(ctx, os.Stdin, os.Stdout, fs.Args()...)
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			return exit.ExitCode(), nil
		}
		if err != nil {
			return 2, err
		}
		return 0, nil
	}

	logs, err := os.MkdirTemp("", "cta-log-")
	if err != nil {
		return 2, err
	}
	shell := func(ctx context.Context, out io.Writer, command string) error {
		return b.Run(ctx, nil, out, "sh", "-c", command)
	}
	start := time.Now()
	failed := check.Run(ctx, cfg.Steps, shell, os.Stdout, logs)
	if ctx.Err() != nil {
		return 2, errors.New("被中斷，這次結果不算")
	}
	if keep {
		result = &record.Result{
			Steps: len(cfg.Steps), Passed: len(cfg.Steps) - failed,
			Took: time.Since(start).Round(100 * time.Millisecond), At: start,
		}
	} else {
		fmt.Println("用了 -config，這次結果不記錄")
	}
	if failed > 0 {
		return 1, nil
	}
	return 0, os.Remove(logs)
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
	fmt.Fprintf(w, "已貼到 %s 的 %.7s：%s\n", repo, commit, summary)
	if !passed {
		return 1, nil
	}
	return 0, nil
}
