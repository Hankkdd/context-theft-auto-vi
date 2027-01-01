package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"

	"cta/internal/box"
	"cta/internal/project"
	"cta/internal/queue"
)

// loadCPUs 讀這台主機的個人設定：重工作能用哪些核心，空字串代表不限制。
// 用固定的核心而不是比例：容器由 Docker 開，不在呼叫者的 cgroup 裡，
// 兩邊釘在同一組核心，合起來才不會超過。
func loadCPUs() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "cta", "machine.yaml")
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var c struct {
		CPUs string `yaml:"cpus"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	// 只寫一個數字多半是想填幾核，但照字面會全部擠在那一顆上
	if !strings.ContainsAny(c.CPUs, ",-") {
		return "", fmt.Errorf("%s: cpus 要填核心編號，例如 0-3 或 0-3,8-11", path)
	}
	return c.CPUs, nil
}

// limited 把指令包成只用指定的核心。子程序會跟著受限。
func limited(cpus string, argv []string) []string {
	if cpus == "" {
		return argv
	}
	return append([]string{"taskset", "--cpu-list", cpus}, argv...)
}

// runLimit 不排隊，只限制核心。直接換成那個指令，訊號和結束碼就都是它自己的。
func runLimit(args []string) (int, error) {
	argv, _, err := parseCommand("limit", args)
	if err != nil {
		return 2, err
	}
	cpus, err := loadCPUs()
	if err != nil {
		return 2, err
	}
	argv = limited(cpus, argv)
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return 2, err
	}
	return 2, syscall.Exec(path, argv, os.Environ())
}

// runQueue 排到位子才在主機上跑指令，回傳它自己的結束碼。
func runQueue(ctx context.Context, args []string, w io.Writer) (code int, err error) {
	argv, shared, err := parseCommand("queue", args)
	if err != nil {
		return 2, err
	}
	cpus, err := loadCPUs()
	if err != nil {
		return 2, err
	}
	seat, err := takeSeat(ctx, strings.Join(argv, " "), shared, w)
	if err != nil {
		return 2, err
	}
	defer func() {
		if e := seat.Release(); e != nil {
			code, err = 2, errors.Join(err, e)
		}
	}()

	argv = limited(cpus, argv)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return 2, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		stopErr := seat.Stop()
		err = <-done
		// 裡面的 cta 被強制結束的話，它的容器還在
		box.RemoveOrphans(context.Background())
		if stopErr != nil {
			return 2, stopErr
		}
	}
	return exitCode(err)
}

// showQueue 列出隊伍，自己不排進去。
func showQueue(ctx context.Context, w io.Writer) (int, error) {
	lines, err := queue.List(ctx)
	if err != nil {
		return 2, err
	}
	if len(lines) == 0 {
		fmt.Fprintln(w, "沒有工作在跑，也沒有人在等")
	}
	for i, line := range lines {
		fmt.Fprintf(w, "%d. %s\n", i+1, line)
	}
	return 0, nil
}

func parseCommand(name string, args []string) (argv []string, shared bool, err error) {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	if name == "queue" {
		flags.BoolVar(&shared, "share", false, "")
	}
	if err := flags.Parse(args); err != nil {
		return nil, false, fmt.Errorf("%w\n%s", err, usage)
	}
	if flags.NArg() == 0 {
		return nil, false, errors.New(usage)
	}
	return flags.Args(), shared, nil
}

// takeSeat 排隊，並清掉上一件當掉時留下的容器。
func takeSeat(ctx context.Context, what string, shared bool, w io.Writer) (*queue.Seat, error) {
	who, err := whoami()
	if err != nil {
		return nil, err
	}
	if r := []rune(what); len(r) > 60 {
		what = string(r[:60]) + "…"
	}
	seat, err := queue.Acquire(ctx, queue.Job{Name: who + "（" + what + "）", Shared: shared}, w)
	if err != nil {
		return nil, err
	}
	if err := seat.Mark(); err != nil {
		return nil, errors.Join(err, seat.Release())
	}
	box.RemoveOrphans(ctx)
	return seat, nil
}

// whoami 是專案名加資料夾名，同專案的幾個 worktree 才分得出來。
func whoami() (string, error) {
	root, err := project.Root(".")
	if err != nil {
		if root, err = os.Getwd(); err != nil { // 不在 git repo 裡也能排隊
			return "", err
		}
	}
	folder := filepath.Base(root)
	cfg, err := project.Load(filepath.Join(root, project.ConfigName))
	if err != nil || strings.EqualFold(cfg.Name, folder) {
		return folder, nil // 沒有或讀不懂 cta.yaml：這裡只是要一個名字
	}
	return cfg.Name + " " + folder, nil
}

// exitCode 把被訊號結束的照 shell 的慣例算成 128 加訊號。
func exitCode(err error) (int, error) {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		if err != nil {
			return 2, err
		}
		return 0, nil
	}
	if s, ok := exit.Sys().(syscall.WaitStatus); ok && s.Signaled() {
		return 128 + int(s.Signal()), nil
	}
	return exit.ExitCode(), nil
}
