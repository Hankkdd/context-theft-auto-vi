package model

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExampleConfig(t *testing.T) {
	c, err := Load("../../models.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Accounts) != 2 || len(c.Jobs["寫程式"]) != 2 ||
		!filepath.IsAbs(c.Accounts[0].Quota.Path) || len(c.Accounts[1].Resets) != 1 {
		t.Fatalf("範例缺少設定或路徑沒有展開：%+v", c)
	}
}

func TestInvalidConfig(t *testing.T) {
	b, err := os.ReadFile("../../models.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ from, to, want string }{
		{"id: codex-provider", "id: claude-provider", "重複"},
		{"accounts: [codex-provider]", "accounts: [missing]", "找不到帳號"},
		{"type: codex", "type: other", "未知"},
		{"effort_option: effort", "effort_option: ''", "需要 id"},
		{"why: 通過寫程式考題", "why: ''", "需要 accounts"},
		{"cost: 0.70", "price: 0.70", "field price not found"},
		{"until: 2026-12-26", "until: 2026-02-31", "YYYY-MM-DD"},
		{"  寫程式:", "  測試: []\n  寫程式:", "至少一個候選"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "models.yaml")
			if err := os.WriteFile(p, []byte(strings.Replace(string(b), tt.from, tt.to, 1)), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(p); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("錯誤應包含 %q，得到 %v", tt.want, err)
			}
		})
	}
}
