//go:build docker

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// 範本壞了，這個 repo 自己的檢查看不出來，所以真的套一次、跑一次。
func TestTemplatesPassAndBlock(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "cta")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, c := range []struct {
		template string
		install  []string
		bad      map[string]string
	}{
		{"go", nil, map[string]string{
			"internal/features/b/b.go": "package b\n",
			"internal/features/a/a.go": "package a\n\nimport _ \"cta-template-go/internal/features/b\"\n",
		}},
		{"node", []string{"corepack", "pnpm", "install"}, map[string]string{
			"src/features/b/index.ts": "export const b = 1;\n",
			"src/features/a/index.ts": "import { b } from '../b/index.js';\n\nexport const a = b;\n",
		}},
	} {
		t.Run(c.template, func(t *testing.T) {
			t.Parallel()
			// 名稱固定，下載過的套件才留得住
			root := filepath.Join(t.TempDir(), "cta-template-"+c.template)
			if err := os.Mkdir(root, 0o755); err != nil {
				t.Fatal(err)
			}
			state := t.TempDir()
			run := func(name string, args ...string) (string, error) {
				cmd := exec.Command(name, args...)
				cmd.Dir = root
				cmd.Env = append(os.Environ(), "XDG_STATE_HOME="+state, "CTA_JOB=") // 不排進這台主機正在用的隊伍
				out, err := cmd.CombinedOutput()
				return string(out), err
			}
			must := func(name string, args ...string) {
				t.Helper()
				if out, err := run(name, args...); err != nil {
					t.Fatalf("%s %q：%v\n%s", name, args, err, out)
				}
			}
			must("git", "init", "-q")
			must(bin, "init", c.template)
			if c.install != nil {
				must("docker", append([]string{"run", "--rm", "-u", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "-e", "HOME=/tmp",
					"-e", "COREPACK_ENABLE_DOWNLOAD_PROMPT=0", "-v", root + ":/w", "-w", "/w", "node:22.23.3-bookworm"}, c.install...)...)
			}
			must(bin, "check", "-again") // 範本內容每次都一樣，不能用上次的結果
			for name, text := range c.bad {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			out, err := run(bin, "check")
			if err == nil || !strings.Contains(out, "features/a") || !strings.Contains(out, "不能引用") {
				t.Errorf("功能互相引用沒擋下：%v\n%s", err, out)
			}
		})
	}
}
