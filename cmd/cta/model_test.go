package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunModelOutsideRepo(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.Mkdir(filepath.Join(dir, "cta"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := `accounts:
  - id: first
    effort_option: effort
    quota: {type: claude, path: quota.json}
  - id: second
    effort_option: reasoningEffort
    quota: {type: codex, path: missing}
jobs:
  寫程式:
    - {accounts: [first], model: example-primary, effort: medium, why: 通過考題}
    - {accounts: [second], model: example-secondary, effort: low, why: 通過考題}
  唯一候選:
    - {accounts: [first], model: example-primary, effort: medium, why: 通過考題}
  過期:
    - {accounts: [first], model: example-old, effort: medium, why: 通過考題, until: 2026-12-25}
`
	if err := os.WriteFile(filepath.Join(dir, "cta", "models.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := `{"cachedUsageUtilization":{"fetchedAtMs":1798273192000,"utilization":{"five_hour":{"utilization":85,"resets_at":"2026-12-26T17:00:00Z"},"seven_day":{"utilization":48,"resets_at":"2026-12-27T00:00:00Z"}}}}`
	if err := os.WriteFile("quota.json", []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 26, 16, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		args []string
		code int
		want []string
	}{
		{nil, 0, []string{"工作類型：", "15.0%", "52.0%", "12/26 17:00", "額度未知"}},
		{[]string{"-config", "cta/models.yaml", "寫程式"}, 0, []string{
			"用 second 的 example-secondary，強度 low", "已用 85.0%",
			`{"providerInstanceId":"second","model":"example-secondary","options":{"reasoningEffort":"low"}}`,
		}},
		{[]string{"不存在"}, 2, []string{"可用的工作類型"}},
		{[]string{"唯一候選"}, 1, []string{"都快用完了", "12/26 17:00 恢復"}},
		{[]string{"過期"}, 2, []string{"沒有可用的候選", "已過期"}},
	} {
		var out, warnings bytes.Buffer
		got, err := runModel(tt.args, &out, &warnings, now)
		if got != tt.code || err != nil {
			t.Fatalf("%v：結束碼 %d，錯誤 %v", tt.args, got, err)
		}
		for _, want := range tt.want {
			if !strings.Contains(out.String(), want) {
				t.Fatalf("%v：輸出缺少 %q\n%s", tt.args, want, &out)
			}
		}
		if len(tt.args) == 0 && (!strings.Contains(warnings.String(), "7h40m0s 前") ||
			!strings.Contains(warnings.String(), "second 讀不到額度，當作正常")) {
			t.Fatalf("缺少資料年齡或額度警告：%s", &warnings)
		}
	}
}
