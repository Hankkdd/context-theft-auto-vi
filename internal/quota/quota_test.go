package quota

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const secret = "private-test-value"

const codexEventFixture = `{"timestamp":"2026-12-26T08:19:52Z","payload":{"rate_limits":{"limit_id":"codex","primary":{"used_percent":19,"window_minutes":10080,"resets_at":null},"secondary":{"used_percent":20.25,"window_minutes":300,"resets_at":1798289434}}}}`

func TestReaders(t *testing.T) {
	tests := []struct {
		kind        string
		makeFixture func(*testing.T, string, bool) string
	}{
		{"claude", makeClaude},
		{"codex", makeCodex},
	}
	for _, tt := range tests {
		t.Run(tt.kind, func(t *testing.T) {
			read, ok := Lookup(tt.kind)
			if !ok {
				t.Fatalf("未登記的額度來源 %s", tt.kind)
			}
			s, err := read(tt.makeFixture(t, t.TempDir(), false))
			if err != nil {
				t.Fatal(err)
			}
			slices.SortFunc(s.Windows, func(a, b Window) int { return int(a.Length/time.Minute - b.Length/time.Minute) })
			at := time.Date(2026, 12, 26, 8, 19, 52, 0, time.UTC)
			want := []Window{{Length: 5 * time.Hour, Used: 20.25, Reset: time.Unix(1798289434, 0)},
				{Length: 168 * time.Hour, Used: 19}}
			if !s.At.Equal(at) || !slices.EqualFunc(s.Windows, want, func(a, b Window) bool {
				return a.Length == b.Length && a.Used == b.Used && a.Reset.Equal(b.Reset)
			}) {
				t.Fatalf("額度格式轉換有誤：%+v", s)
			}
			for _, path := range []string{tt.makeFixture(t, t.TempDir(), true), filepath.Join(t.TempDir(), "missing")} {
				_, err := read(path)
				if err == nil || strings.Contains(err.Error(), secret) {
					t.Fatalf("錯誤需要可讀且不可帶出私人內容，得到 %v", err)
				}
			}
		})
	}
}

func writeFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeClaude(t *testing.T, dir string, invalid bool) string {
	t.Helper()
	path := filepath.Join(dir, "quota.json")
	doc := `{"unrelated":"private-test-value","cachedUsageUtilization":{"fetchedAtMs":1798273192000,"utilization":{"five_hour":{"utilization":99,"utilization_precise":20.25,"resets_at":"2026-12-26T12:50:34Z"},"seven_day":{"utilization":19,"resets_at":null}}}}`
	if invalid {
		doc = strings.Replace(doc, "2026-12-26T12:50:34Z", secret, 1)
	}
	writeFixture(t, path, doc)
	return path
}

func makeCodex(t *testing.T, dir string, invalid bool) string {
	t.Helper()
	day := filepath.Join(dir, "2026", "12", "26")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	event := codexEventFixture
	if invalid {
		event = strings.Replace(event, "2026-12-26T08:19:52Z", secret, 1)
	}
	validLong := strings.Replace(event, `"timestamp"`, `"ignored":"`+strings.Repeat("x", 3*tailBlock)+`","timestamp"`, 1)
	null := `{"timestamp":"2026-12-26T08:20:52Z","payload":{"rate_limits":{"limit_id":"codex","primary":null,"secondary":null}}}`
	other := strings.NewReplacer(`"limit_id":"codex"`, `"limit_id":"other"`, "08:19:52", "08:21:52").Replace(event)
	partial := strings.Replace(event, "08:19:52", "08:22:52", 1)
	writeFixture(t, filepath.Join(day, "first.jsonl"), validLong+"\n"+null+"\n"+other+"\n"+partial[:len(partial)-3])
	second := filepath.Join(day, "last.jsonl")
	writeFixture(t, second, strings.Replace(event, "08:19:52", "08:18:52", 1)+"\n")
	mod := time.Now()
	if err := os.Chtimes(second, mod.Add(time.Hour), mod.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	older := filepath.Join(day, "older.jsonl")
	writeFixture(t, older, strings.Replace(event, "08:19:52", "08:29:52", 1)+"\n")
	if err := os.Chtimes(older, mod.Add(-48*time.Hour), mod.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOverusedCountsAsFull(t *testing.T) {
	used := 103.5
	w, err := window(5*time.Hour, &used, time.Time{})
	if err != nil || w.Used != 100 {
		t.Fatalf("超用應當成用滿：%+v %v", w, err)
	}
}
