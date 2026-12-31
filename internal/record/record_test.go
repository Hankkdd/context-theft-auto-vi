package record

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveLoadPrune(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if _, found, err := Load("none"); found || err != nil {
		t.Fatalf("沒記過的內容：%v, %v", found, err)
	}
	d, err := dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(d, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range keep + 20 {
		p := filepath.Join(d, fmt.Sprintf("old%d", i))
		if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-time.Duration(keep+100-i) * time.Minute)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	want := Result{Steps: 3, Passed: 2, Took: time.Second, At: time.Unix(1, 0).UTC()}
	if err := Save("abc", want); err != nil {
		t.Fatal(err)
	}
	if got, found, err := Load("abc"); !found || err != nil || got != want {
		t.Errorf("讀回來不一樣：%+v, %v, %v", got, found, err)
	}
	entries, err := os.ReadDir(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != keep {
		t.Errorf("該剩 %d 筆，實得 %d", keep, len(entries))
	}
	if _, found, _ := Load("old0"); found {
		t.Error("最舊的該被清掉")
	}
}
