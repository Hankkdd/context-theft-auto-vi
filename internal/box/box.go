// Package box 開一個連不到外面的環境來執行指令。
//
// 服務和指令共用同一個只有本機迴路的網路，所以指令用 127.0.0.1 連得到資料庫，
// 但連不到外部網站，也連不到這台主機上正在跑的正式服務。
package box

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"cta/internal/project"
)

const (
	pidLabel   = "cta.pid"
	ownerLabel = "cta.uid"
	readyWait  = time.Minute
)

// Box 是一次執行用的環境，用完要 Close。
type Box struct {
	Tree string // 複本在任何指令動它之前的 git tree 雜湊

	cfg     *project.Config
	cpus    string // 容器能用哪些核心，空的不限制
	src     string // 專案檔案的複本
	cache   string // 跨次保留，放下載的套件和編譯快取
	prefix  string
	network string
	n       atomic.Int64
	started []string
}

// Open 複製檔案、跑 setup、把服務開好。cpus 是全部容器能用的核心，空的不限制。
func Open(ctx context.Context, cfg *project.Config, root, cpus string) (*Box, error) {
	RemoveOrphans(ctx)
	userCache, err := os.UserCacheDir()
	if err != nil {
		return nil, err
	}
	src, err := os.MkdirTemp("", "cta-src-")
	if err != nil {
		return nil, err
	}
	b := &Box{
		cfg: cfg, cpus: cpus, src: src, network: "none",
		cache:  filepath.Join(userCache, "cta", cfg.Name),
		prefix: "cta-" + strings.TrimPrefix(filepath.Base(src), "cta-src-"),
	}
	if err := b.prepare(ctx, root); err != nil {
		return nil, errors.Join(err, b.Close())
	}
	return b, nil
}

func (b *Box) prepare(ctx context.Context, root string) error {
	var err error
	if b.Tree, err = project.Snapshot(root, b.src); err != nil {
		return err
	}
	if err := os.MkdirAll(b.cache, 0o755); err != nil {
		return err
	}
	if b.cfg.Setup != "" {
		var out bytes.Buffer // 下載訊息很長，成功時不印
		if err := b.run(ctx, "bridge", nil, &out, "sh", "-c", b.cfg.Setup); err != nil {
			return fmt.Errorf("setup 失敗: %w\n%s", err, &out)
		}
	}
	for _, s := range b.cfg.Services {
		if err := b.start(ctx, s); err != nil {
			return fmt.Errorf("服務 %s: %w", s.Name, err)
		}
	}
	return nil
}

// start 開一個服務並等它可以用。第一個服務的網路就是整個環境的網路。
func (b *Box) start(ctx context.Context, s project.Service) error {
	name := b.prefix + "-" + s.Name
	args := append([]string{"run", "--detach"}, b.common(name, b.network, s.Env)...)
	for _, t := range s.Tmpfs {
		args = append(args, "--tmpfs", t)
	}
	b.started = append(b.started, name)
	if err := docker(ctx, append(args, s.Image)...); err != nil {
		return err
	}
	if b.network == "none" {
		b.network = "container:" + name
	}

	ctx, cancel := context.WithTimeout(ctx, readyWait)
	defer cancel()
	for {
		err := docker(ctx, "exec", name, "sh", "-c", s.Ready)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s內沒有準備好: %w", readyWait, err)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Run 在環境裡執行指令。可以同時呼叫。
func (b *Box) Run(ctx context.Context, in io.Reader, out io.Writer, argv ...string) error {
	return b.run(ctx, b.network, in, out, argv...)
}

func (b *Box) run(ctx context.Context, network string, in io.Reader, out io.Writer, argv ...string) error {
	name := fmt.Sprintf("%s-run%d", b.prefix, b.n.Add(1))
	env := map[string]string{"HOME": "/cache"}
	maps.Copy(env, b.cfg.Env)
	args := append([]string{"run"}, b.common(name, network, env)...)
	args = append(args,
		"--init", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"--volume", b.src+":/src", "--volume", b.cache+":/cache",
		// 測試多半在暫存資料夾寫小檔，放記憶體快很多。exec：go test 的執行檔也放這裡
		"--tmpfs", "/tmp:exec,mode=1777,size=8g",
		"--workdir", "/src", "--entrypoint", argv[0])
	if in != nil {
		args = append(args, "--interactive")
	}
	args = append(append(args, b.cfg.Image), argv[1:]...)

	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, out
	// 只結束 docker 指令的話，容器會繼續跑
	cmd.Cancel = func() error { return remove(name) }
	cmd.WaitDelay = 15 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func (b *Box) common(name, network string, env map[string]string) []string {
	args := []string{
		"--rm", "--name", name, "--network", network,
		"--label", pidLabel + "=" + strconv.Itoa(os.Getpid()),
		"--label", ownerLabel + "=" + strconv.Itoa(os.Getuid()),
	}
	if b.cpus != "" {
		args = append(args, "--cpuset-cpus", b.cpus)
	}
	for _, k := range slices.Sorted(maps.Keys(env)) {
		args = append(args, "--env", k+"="+env[k])
	}
	return args
}

// Close 刪掉服務和檔案複本，快取留著。
func (b *Box) Close() error {
	var errs []error
	for _, name := range slices.Backward(b.started) {
		errs = append(errs, remove(name))
	}
	return errors.Join(append(errs, os.RemoveAll(b.src))...)
}

// remove 不用呼叫者的 ctx：按 Ctrl-C 之後也要刪得掉。
func remove(name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return docker(ctx, "rm", "--force", "--volumes", name)
}

// RemoveOrphans 刪掉上次被強制結束而留下的容器。只碰自己開的、行程已經不在的。
func RemoveOrphans(ctx context.Context) {
	out, err := exec.CommandContext(ctx, "docker", "ps", "--all",
		"--filter", "label="+ownerLabel+"="+strconv.Itoa(os.Getuid()),
		"--format", `{{.Names}} {{.Label "`+pidLabel+`"}}`).Output()
	if err != nil {
		return // docker 有問題的話，接下來開服務時會報
	}
	for line := range strings.Lines(string(out)) {
		name, pid, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || pid == "" {
			continue
		}
		if _, err := os.Stat("/proc/" + pid); errors.Is(err, os.ErrNotExist) {
			_ = remove(name)
		}
	}
}

func docker(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	return nil
}
