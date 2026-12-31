package github

import (
	"strings"
	"testing"
)

func TestRepo(t *testing.T) {
	for _, url := range []string{
		"https://github.com/example/demo.git",
		"https://github.com/example/demo",
		"git@github.com:example/demo.git",
		"ssh://git@github.com/example/demo.git",
	} {
		if got, err := Repo(url); got != "example/demo" || err != nil {
			t.Errorf("%s：%q, %v", url, got, err)
		}
	}
	for _, url := range []string{"https://gitlab.com/example/demo", "/tmp/demo.git", "https://token123@example.com/github.com/a/b"} {
		_, err := Repo(url)
		if err == nil || strings.Contains(err.Error(), "token123") {
			t.Errorf("%s 該被拒絕且不洩漏帳密：%v", url, err)
		}
	}
}
