package scaffold

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

var fake = fstest.MapFS{
	"common/AGENTS.md.tmpl":       {Data: []byte("# {{name}}")},
	"common/_next.txt":            {Data: []byte("共通\n")},
	"common/shared":               {Data: []byte("common")},
	"demo/shared":                 {Data: []byte("demo")},
	"demo/_next.txt":              {Data: []byte("裝 {{name}}\n")},
	"demo/cmd/{{name}}/main.tmpl": {Data: []byte("{{name}}")},
	"demo/.gitignore.tmpl":        {Data: []byte("/{{name}}")},
	"other/only-in-other":         {Data: []byte("x")},
	"not-a-template.go":           {Data: []byte("x")},
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestApply(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("原本的"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Apply(fake, "demo", dir, "app")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".gitignore", "cmd/app/main", "shared"}; !slices.Equal(r.Created, want) {
		t.Errorf("新增的不對：%q", r.Created)
	}
	if !slices.Equal(r.Kept, []string{"AGENTS.md"}) || read(t, dir, "AGENTS.md") != "原本的" {
		t.Errorf("已有的檔案不能動：%q", r.Kept)
	}
	if read(t, dir, "cmd/app/main") != "app" || read(t, dir, ".gitignore") != "/app" || read(t, dir, "shared") != "demo" {
		t.Error("名稱沒替換，或範本沒蓋過 common")
	}
	if r.Next != "裝 app\n共通\n" {
		t.Errorf("接下來的說明不對：%q", r.Next)
	}
}

func TestApplyUnknown(t *testing.T) {
	for _, name := range []string{"沒有", "common", "../demo", "not-a-template.go"} {
		dir := t.TempDir()
		_, err := Apply(fake, name, dir, "app")
		if err == nil || !strings.Contains(err.Error(), "demo、other") {
			t.Errorf("%s：該列出可用範本，實得 %v", name, err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("%s：不該寫任何檔案", name)
		}
	}
}

// 專案裡指到外面的資料夾連結，不能讓範本寫到專案外。
func TestApplyStaysInside(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "cmd")); err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(fake, "demo", dir, "app"); err == nil {
		t.Error("該報錯")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Error("寫到專案外了")
	}
}

func TestProjectName(t *testing.T) {
	for dir, want := range map[string]string{"/a/My_App 2": "myapp2", "/a/-x-y-": "x-y", "/a/專案": ""} {
		got, err := ProjectName(dir)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%s → %q, %v", dir, got, err)
		}
	}
}
