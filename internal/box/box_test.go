//go:build docker

package box

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"cta/internal/project"
)

func open(t *testing.T, cfg *project.Config) *Box {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	root := t.TempDir()
	for name, text := range map[string]string{".gitignore": ".env\n", ".env": "PASSWORD=x", "a.txt": "原本"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	cfg.Name, cfg.Image = "box-test", "alpine:3.20"
	b, err := Open(context.Background(), cfg, root, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.Close(); err != nil {
			t.Error(err)
		}
		if got := containers(t, b.prefix); got != "" {
			t.Errorf("容器沒清乾淨：%s", got)
		}
		if b, err := os.ReadFile(filepath.Join(root, "a.txt")); err != nil || string(b) != "原本" {
			t.Errorf("專案的檔案被改了：%q, %v", b, err)
		}
	})
	return b
}

func containers(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("docker", "ps", "--all", "--quiet", "--filter", "name="+name).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func sh(t *testing.T, b *Box, cmd string) string {
	t.Helper()
	var out bytes.Buffer
	if err := b.Run(context.Background(), nil, &out, "sh", "-c", cmd); err != nil {
		t.Fatalf("%s: %v\n%s", cmd, err, &out)
	}
	return strings.TrimSpace(out.String())
}

// 指令連得到服務，但網路上只有本機迴路；setup 才有對外網路。
func TestIsolation(t *testing.T) {
	b := open(t, &project.Config{
		Setup: "ls /sys/class/net > /cache/setup-net",
		Services: []project.Service{{
			Name: "db", Image: "postgres:17-alpine", Env: map[string]string{"POSTGRES_PASSWORD": "x"},
			Tmpfs: []string{"/var/lib/postgresql/data"}, Ready: "pg_isready -h 127.0.0.1",
		}},
	})
	if got := sh(t, b, "cat /cache/setup-net"); !strings.Contains(got, "eth0") {
		t.Fatalf("setup 該有對外網路，實得 %q", got)
	}
	if got := sh(t, b, "ls /sys/class/net; ip route"); got != "lo" {
		t.Errorf("該只有本機迴路、沒有路由，實得 %q", got)
	}
	sh(t, b, "nc -z 127.0.0.1 5432")
	if got := sh(t, b, "ls -A; echo 改掉 > a.txt"); got != ".gitignore\na.txt" {
		t.Errorf("該只看得到 git 看得到的檔案，實得 %q", got)
	}
}

func TestCancelRemovesContainer(t *testing.T) {
	b := open(t, &project.Config{})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	if err := b.Run(ctx, nil, &bytes.Buffer{}, "sleep", "60"); err != context.DeadlineExceeded {
		t.Errorf("該回報逾時，實得 %v", err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("中止花了 %s", d)
	}
}

// 上次被 kill -9 留下的容器要清掉；別人的、還在跑的不能碰。
func TestRemoveOrphans(t *testing.T) {
	dead := exec.Command("true")
	if err := dead.Run(); err != nil {
		t.Fatal(err)
	}
	start := func(suffix string, labels ...string) string {
		t.Helper()
		name := "cta-orphan-test-" + suffix
		args := []string{"run", "--detach", "--rm", "--network", "none", "--name", name}
		for _, l := range labels {
			args = append(args, "--label", l)
		}
		if err := docker(context.Background(), append(args, "alpine:3.20", "sleep", "60")...); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = remove(name) })
		return name
	}
	alive := pidLabel + "=" + strconv.Itoa(os.Getpid())
	owner := ownerLabel + "=" + strconv.Itoa(os.Getuid())
	deadPID := pidLabel + "=" + strconv.Itoa(dead.Process.Pid)
	orphan := start("orphan", deadPID, owner)
	running := start("running", alive, owner)
	other := start("other", deadPID, ownerLabel+"=99999")

	RemoveOrphans(context.Background())
	if containers(t, orphan) != "" {
		t.Error("殘留的容器沒清掉")
	}
	if containers(t, running) == "" || containers(t, other) == "" {
		t.Error("刪到不該刪的容器")
	}
}
