package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, text string) (*Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), ConfigName)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

func TestLoad(t *testing.T) {
	c, err := load(t, "name: demo\nimage: alpine\nsteps:\n  - {name: 甲, run: 'true', forbid: '^SKIP'}\n  - {name: 乙, run: 'true', timeout: 5s}\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Steps[0].Timeout != defaultTimeout || c.Steps[1].Timeout != 5*time.Second {
		t.Errorf("時間上限不對：%v、%v", c.Steps[0].Timeout, c.Steps[1].Timeout)
	}
	if !c.Steps[0].Forbid.MatchString("SKIP x") || c.Steps[1].Forbid.Regexp != nil {
		t.Error("forbid 沒有照設定讀進來")
	}
}

// 寫錯的設定要報錯，不能變成少檢查一項還顯示全過。
func TestLoadRejects(t *testing.T) {
	const ok = "name: demo\nimage: alpine\n"
	for want, text := range map[string]string{
		"steps 是空的":    ok,
		"forbidden":    ok + "steps: [{name: 甲, run: 'true', forbidden: x}]",
		"缺 name 或 run": ok + "steps: [{name: 甲}]",
		"重複":           ok + "steps: [{name: 甲, run: a}, {name: 甲, run: b}]",
		"第 3 行":        ok + "steps: [{name: 甲, run: a, forbid: '('}]",
		"只能用小寫":        "name: ../x\nimage: alpine\nsteps: [{name: 甲, run: a}]",
		"warn":         ok + "steps: [{name: 甲, run: a, warn: x}]",
		"不能同時有":        ok + "steps: [{name: 甲, run: a, baseline: x, related: b}]",
		"相對路徑":         ok + "steps: [{name: 甲, run: a, baseline: ../x}]",
		"ready":        ok + "services: [{name: db, image: x}]\nsteps: [{name: 甲, run: a}]",
	} {
		if _, err := load(t, text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("該報 %q，實得 %v", want, err)
		}
	}
}

func TestLoadBaselines(t *testing.T) {
	c, err := load(t, "name: demo\nimage: alpine\nsteps:\n  - {name: 甲, run: 'true', baseline: base}\n  - {name: 乙, run: 'true'}\n")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := c.LoadBaselines(root); err == nil || !strings.Contains(err.Error(), "基準檔讀不到") {
		t.Fatalf("沒有基準檔要報錯，實得 %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "base"), []byte("# 註解\n\n  甲 (1 > 0)\r\n乙\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.LoadBaselines(root); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Steps[0].Accepted, "|"); got != "甲 (1 > 0)|乙" || c.Steps[1].Accepted != nil {
		t.Errorf("基準內容不對：%q、%v", got, c.Steps[1].Accepted)
	}
}

func TestSnapshot(t *testing.T) {
	root, dst := t.TempDir(), t.TempDir()
	write := func(name, text string, mode os.FileMode) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", ".env\n", 0o644)
	write(".env", "PASSWORD=x", 0o600)
	write("old.txt", "刪掉的", 0o644)
	write("a/中文 檔名.sh", "舊", 0o755)
	if err := os.Symlink("a", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}} {
		if _, err := git(root, args...); err != nil {
			t.Fatal(err)
		}
	}
	write("a/中文 檔名.sh", "改過還沒 add", 0o755)
	write("new.txt", "還沒 add 的新檔", 0o644)
	if err := os.Remove(filepath.Join(root, "old.txt")); err != nil {
		t.Fatal(err)
	}

	if _, err := Snapshot(root, dst); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", "old.txt", ".git"} {
		if _, err := os.Lstat(filepath.Join(dst, name)); !os.IsNotExist(err) {
			t.Errorf("%s 不該出現在複本裡：%v", name, err)
		}
	}
	got, err := os.ReadFile(filepath.Join(dst, "link", "中文 檔名.sh"))
	if err != nil || string(got) != "改過還沒 add" {
		t.Errorf("該是工作目錄現在的內容，實得 %q, %v", got, err)
	}
	if info, err := os.Stat(filepath.Join(dst, "a/中文 檔名.sh")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("執行權限沒保留：%v, %v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "new.txt")); err != nil {
		t.Error(err)
	}
}
