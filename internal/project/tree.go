package project

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Changed 列出現在的檔案（含還沒 commit 的）和 ref 不一樣的，刪掉的不算。
// 和共同祖先比：別人後來合進 ref 的改動不是這裡改的。
func Changed(root, ref string) ([]string, error) {
	base, err := git(root, "merge-base", ref, "HEAD")
	if err != nil {
		return nil, err
	}
	changed, err := git(root, "diff", "-z", "--name-only", "--no-renames", "--diff-filter=d", strings.TrimSpace(string(base)), "--")
	if err != nil {
		return nil, err
	}
	added, err := git(root, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	names := strings.Split(string(changed)+string(added), "\x00")
	return names[:len(names)-1], nil
}

// Tree 算出現在的內容 commit 之後的 tree 雜湊。
func Tree(root string) (tree string, err error) {
	tmp, err := os.MkdirTemp("", "cta-src-")
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	return Snapshot(root, tmp)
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
