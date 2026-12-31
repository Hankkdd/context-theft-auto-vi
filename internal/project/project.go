// Package project 讀專案的 cta.yaml，並複製一份要檢查的檔案。
package project

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// ConfigName 是每個專案根目錄的設定檔。
const ConfigName = "cta.yaml"

// Config 是一個專案怎麼檢查。這裡不認得任何語言，只有映像、指令和環境變數。
type Config struct {
	Name     string            `yaml:"name"`  // 快取的資料夾名稱，同專案的 worktree 共用
	Image    string            `yaml:"image"` // 指令在哪個映像裡跑
	Env      map[string]string `yaml:"env"`
	Setup    string            `yaml:"setup"` // 唯一連得到網路的指令，用來下載相依套件
	Services []Service         `yaml:"services"`
	Steps    []Step            `yaml:"steps"`
}

// Service 是檢查時要一起開的東西，例如資料庫。用完就刪，指令用 127.0.0.1 連它。
type Service struct {
	Name  string            `yaml:"name"`
	Image string            `yaml:"image"`
	Env   map[string]string `yaml:"env"`
	Tmpfs []string          `yaml:"tmpfs"`
	Ready string            `yaml:"ready"` // 在服務的容器裡執行，成功代表可以用了
}

// Step 是一項檢查，結束碼 0 才算過。各項同時跑，不能依賴彼此的結果。
type Step struct {
	Name    string        `yaml:"name"`
	Run     string        `yaml:"run"`
	Forbid  Regexp        `yaml:"forbid"` // 輸出有符合的行就算失敗，例如被跳過的測試
	Show    Regexp        `yaml:"show"`   // 失敗時只印符合的行；沒設就印最後幾行
	Timeout time.Duration `yaml:"timeout"`
	// Baseline 是相對於專案根目錄的檔案。設了之後輸出的每一行是一個問題，不在檔案裡的算失敗。
	Baseline string   `yaml:"baseline"`
	Accepted []string `yaml:"-"` // Baseline 的內容，由 LoadBaselines 填
}

// Regexp 讓設定檔寫錯的規則在讀取時就報錯。
type Regexp struct{ *regexp.Regexp }

func (r *Regexp) UnmarshalYAML(n *yaml.Node) error {
	re, err := regexp.Compile(n.Value)
	if err != nil {
		return fmt.Errorf("第 %d 行: %w", n.Line, err)
	}
	r.Regexp = re
	return nil
}

const defaultTimeout = 10 * time.Minute

var safeName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Load 讀設定檔。不認得的欄位算錯誤，打錯字才不會讓一項檢查悄悄消失。
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func (c *Config) validate() error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	if !safeName.MatchString(c.Name) {
		bad("name %q 只能用小寫英文、數字和 -", c.Name)
	}
	if c.Image == "" {
		bad("缺 image")
	}
	if len(c.Steps) == 0 {
		bad("steps 是空的，等於什麼都沒檢查")
	}
	seen := map[string]bool{}
	for i := range c.Steps {
		s := &c.Steps[i]
		if s.Name == "" || strings.TrimSpace(s.Run) == "" {
			bad("第 %d 項檢查缺 name 或 run", i+1)
		}
		if seen[s.Name] {
			bad("檢查 %q 重複", s.Name)
		}
		seen[s.Name] = true
		if s.Timeout < 0 {
			bad("檢查 %q 的 timeout 是負的", s.Name)
		}
		if s.Timeout == 0 {
			s.Timeout = defaultTimeout
		}
		if s.Baseline != "" && !filepath.IsLocal(s.Baseline) {
			bad("檢查 %q 的 baseline 要是專案裡的相對路徑", s.Name)
		}
	}
	for _, s := range c.Services {
		if !safeName.MatchString(s.Name) || s.Image == "" || s.Ready == "" {
			bad("服務 %q 要有合法的 name、image 和 ready", s.Name)
		}
	}
	return errors.Join(errs...)
}

// LoadBaselines 讀各項檢查的基準檔。和 Load 分開：試跑指令時不需要基準檔，
// 第一次產生基準也要靠試跑。
func (c *Config) LoadBaselines(root string) error {
	for i := range c.Steps {
		s := &c.Steps[i]
		if s.Baseline == "" {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, s.Baseline))
		if err != nil {
			return fmt.Errorf("檢查 %q 的基準檔讀不到（沒有要接受的問題也要建一個空檔）: %w", s.Name, err)
		}
		s.Accepted = nil
		for line := range strings.Lines(string(b)) {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				s.Accepted = append(s.Accepted, line)
			}
		}
	}
	return nil
}

// Root 找出 dir 所在專案的根目錄。
func Root(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--show-toplevel")
	return strings.TrimSuffix(string(out), "\n"), err
}

// Head 回傳 HEAD 的 commit 和它的 tree 雜湊。
func Head(root string) (commit, tree string, err error) {
	out, err := git(root, "rev-parse", "HEAD", "HEAD^{tree}")
	if err != nil {
		return "", "", err
	}
	commit, tree, _ = strings.Cut(strings.TrimSpace(string(out)), "\n")
	return commit, tree, nil
}

// PushURL 回傳目前分支會推過去的 remote 網址。
func PushURL(root string) (string, error) {
	// 以下幾項沒設定時 git 會回錯誤，當成空的
	get := func(args ...string) string {
		out, _ := git(root, args...)
		return strings.TrimSpace(string(out))
	}
	branch := get("symbolic-ref", "--quiet", "--short", "HEAD")
	name := cmp.Or(
		get("config", "branch."+branch+".pushRemote"),
		get("config", "remote.pushDefault"),
		get("config", "branch."+branch+".remote"),
		"origin")
	out, err := git(root, "remote", "get-url", "--push", name)
	if err != nil {
		return "", fmt.Errorf("找不到 remote %q，先用 git remote add 設定並 push: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Snapshot 把 git 看得到的檔案（含還沒 commit 的新檔）複製到 dst，
// 回傳這份複本 commit 之後的 tree 雜湊。
//
// 被 gitignore 的不複製：.env 之類的密碼進不了檢查環境，
// 只在自己電腦上有的檔案也不會讓檢查誤過。
func Snapshot(root, dst string) (tree string, err error) {
	out, err := git(root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return "", err
	}
	for _, name := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		if err := copyFile(filepath.Join(root, name), filepath.Join(dst, name)); err != nil {
			return "", fmt.Errorf("複製 %s: %w", name, err)
		}
	}
	return treeOf(root, dst)
}

// treeOf 借用 root 的 repo 設定（換行轉換、屬性）算 dir 的 tree 雜湊。
// 索引和新物件都寫在暫存目錄，專案的 repo 不會變。
func treeOf(root, dir string) (string, error) {
	out, err := git(root, "rev-parse", "--path-format=absolute", "--git-dir", "--git-path", "objects")
	if err != nil {
		return "", err
	}
	gitDir, objects, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	tmp, err := os.MkdirTemp("", "cta-tree-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(tmp) }() // 暫存檔刪不掉也不影響結果
	env := []string{
		"GIT_DIR=" + gitDir,
		"GIT_WORK_TREE=" + dir,
		"GIT_INDEX_FILE=" + filepath.Join(tmp, "index"),
		"GIT_OBJECT_DIRECTORY=" + tmp,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + objects,
	}
	// 先放進 HEAD 的內容：已經帶 CRLF 進版控的檔案，git 不會再轉換行，這裡要一致
	if _, err := gitEnv(dir, env, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		if _, err := gitEnv(dir, env, "-c", "core.splitIndex=false", "read-tree", "HEAD"); err != nil {
			return "", err
		}
	}
	// --force：已經在版控、但符合 gitignore 的檔案也要算進去
	if _, err := gitEnv(dir, env, "-c", "core.splitIndex=false", "add", "--all", "--force"); err != nil {
		return "", err
	}
	out, err = gitEnv(dir, env, "write-tree")
	return strings.TrimSpace(string(out)), err
}

func copyFile(src, dst string) error {
	info, err := os.Lstat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil // 刪了但還沒 commit
	}
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case !info.Mode().IsRegular():
		return errors.New("不支援子模組或特殊檔案")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

func git(dir string, args ...string) ([]byte, error) {
	return gitEnv(dir, nil, args...)
}

func gitEnv(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}
