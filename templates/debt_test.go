package templates_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// 這些模組都不存在：要上網查才列得出來的寫法，在沒有網路的檢查環境裡會失敗。
func TestDebtListsDirectModulesOffline(t *testing.T) {
	script, err := filepath.Abs("go/scripts/debt.sh")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mod := `module demo

go 1.26

require example.invalid/single v1.0.0

require (
	// 說明
	example.invalid/direct v1.2.3
	example.invalid/hidden v0.1.0 // indirect
)

replace example.invalid/direct => example.invalid/fork v1.0.0
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if want := "module example.invalid/single\nmodule example.invalid/direct\n"; err != nil || string(out) != want {
		t.Errorf("%v\n%s", err, out)
	}
}
