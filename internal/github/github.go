// Package github 透過 gh 在 commit 上設狀態。
package github

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// statusName 固定不變，PR 的必過檢查才能指定它。
const statusName = "cta check"

var (
	remoteURL = regexp.MustCompile(`^(?:https://(?:[^/@]+@)?github\.com/|ssh://git@github\.com(?::22)?/|git@github\.com:)([\w.-]+/[\w.-]+?)(?:\.git)?/?$`)
	userInfo  = regexp.MustCompile(`//[^/@]+@`)
)

// Repo 從 remote 網址取出 owner/name。
func Repo(url string) (string, error) {
	m := remoteURL.FindStringSubmatch(url)
	if m == nil {
		// 網址裡可能夾著 token，印出來前拿掉
		return "", fmt.Errorf("remote %s 不是 github.com，只能貼到 GitHub；用 git remote -v 確認推到哪裡",
			userInfo.ReplaceAllString(url, "//"))
	}
	return m[1], nil
}

// SetStatus 在 repo 的 commit 上設 cta check 的狀態。
func SetStatus(ctx context.Context, repo, commit string, passed bool, description string) error {
	state := "failure"
	if passed {
		state = "success"
	}
	out, err := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "--silent",
		"--method", "POST", "repos/"+repo+"/statuses/"+commit,
		"-f", "state="+state, "-f", "context="+statusName, "-f", "description="+description,
	).CombinedOutput()
	switch {
	case err == nil:
		return nil
	case errors.Is(err, exec.ErrNotFound):
		return errors.New("找不到 gh：裝好 GitHub CLI、執行 gh auth login 後再跑一次")
	case strings.Contains(string(out), "No commit found for SHA"):
		return fmt.Errorf("%s 上沒有 commit %.7s：先 git push，再跑 cta report", repo, commit)
	}
	return fmt.Errorf("gh 沒有送成功（用 gh auth status 確認登入和權限）：%w: %s", err, strings.TrimSpace(string(out)))
}
