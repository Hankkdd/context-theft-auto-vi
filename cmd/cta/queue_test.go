package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain 讓測試執行檔可以當成 cta 來跑：訊號和當掉要用真的行程才測得到。
func TestMain(m *testing.M) {
	if os.Getenv("CTA_TEST_AS_MAIN") != "" {
		main()
	}
	os.Exit(m.Run())
}

// isolateQueue 讓測試用自己的隊伍和設定，不碰這台主機正在用的。
func isolateQueue(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CTA_JOB", "")
}

// proc 是一個真的 cta 行程。
type proc struct {
	*exec.Cmd
	t   *testing.T
	out bytes.Buffer // 行程結束後才能讀
}

// spawn 在 dir 開一個 cta。PATH 裡的 cta 也是這份程式，裡面才能再叫自己。
func (f *fixture) spawn(dir string, args ...string) *proc {
	f.t.Helper()
	self, err := os.Executable()
	if err != nil {
		f.t.Fatal(err)
	}
	f.script("cta", `CTA_TEST_AS_MAIN=1 exec `+self+` "$@"`)
	p := &proc{Cmd: exec.Command(filepath.Join(f.bin, "cta"), args...), t: f.t}
	p.Dir, p.Stdout, p.Stderr = dir, &p.out, &p.out
	p.WaitDelay = time.Second // 被強制結束時，留下的子程序還握著輸出
	if err := p.Start(); err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (p *proc) code(want int) string {
	p.t.Helper()
	_ = p.Wait() // 結束碼在下面比
	if got := p.ProcessState.ExitCode(); got != want {
		p.t.Fatalf("%v 結束碼 %d，要 %d：\n%s", p.Args[1:], got, want, &p.out)
	}
	return p.out.String()
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等不到：", what)
}

func (f *fixture) lines(name string) []string {
	b, _ := os.ReadFile(filepath.Join(f.root, name)) // 還沒寫就是空的
	return strings.Fields(string(b))
}

// tickets 是隊伍裡有幾張票。
func tickets(t *testing.T) int {
	got, err := filepath.Glob(filepath.Join(os.Getenv("XDG_STATE_HOME"), "cta", "queue", "[0-9]*"))
	if err != nil {
		t.Fatal(err)
	}
	return len(got)
}

// 例子 1、2：兩個專案同時檢查，後到的自動等，並看得到前面是誰。
func TestChecksOfTwoProjectsTakeTurns(t *testing.T) {
	f := newFixture(t)
	log := filepath.Join(f.root, "log")
	f.docker("echo in >> " + log + "; while [ ! -e " + f.root + "/go ]; do sleep 0.05; done; echo out >> " + log)
	other := filepath.Join(t.TempDir(), "w145")
	if out, err := exec.Command("git", "init", "-q", other).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(other, "cta.yaml"), []byte("name: second\nimage: none\nsteps:\n  - {name: 乙, run: 'true'}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	first := f.spawn(other, "check")
	until(t, "第一件開始", func() bool { return len(f.lines("log")) == 1 })
	second := f.spawn(f.root, "check")
	until(t, "第二件排進來", func() bool { return tickets(t) == 2 })
	time.Sleep(500 * time.Millisecond) // 給它機會搶跑
	f.write("go", "")
	first.code(0)
	if out := second.code(0); !strings.Contains(out, "前面 1 件：second w145（cta check），已跑 幾秒") {
		t.Errorf("沒說前面是誰：%s", out)
	}
	if got := strings.Join(f.lines("log"), " "); got != "in out in out" {
		t.Errorf("兩件同時跑了：%s", got)
	}
}

// 例子 3：並行的可以兩件一起跑，不和檢查同時跑。
func TestSharedJobsRunTogetherButNotWithACheck(t *testing.T) {
	f := newFixture(t)
	f.docker("echo check >> " + f.root + "/log")
	// 兩件都要看到對方開始才會結束，沒有一起跑就會卡住
	meet := "echo walk >> log; while [ $(grep -c walk log) -lt 2 ]; do sleep 0.05; done; sleep 0.5; echo done >> log"
	a := f.spawn(f.root, "queue", "-share", "--", "sh", "-c", meet)
	until(t, "第一件開始", func() bool { return len(f.lines("log")) == 1 })
	b := f.spawn(f.root, "queue", "-share", "--", "sh", "-c", meet)
	until(t, "第二件開始", func() bool { return len(f.lines("log")) == 2 })
	c := f.spawn(f.root, "check")
	a.code(0)
	b.code(0)
	c.code(0)
	if got := strings.Join(f.lines("log"), " "); got != "walk walk done done check" {
		t.Errorf("順序不對：%s", got)
	}
}

// 例子 4：limit 不排隊，但和容器用同一組核心。
func TestLimitSkipsTheQueueButKeepsTheCores(t *testing.T) {
	f := newFixture(t)
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	cpu := regexp.MustCompile(`Cpus_allowed_list:\s*(\d+)`).FindSubmatch(status)
	cores := string(cpu[1]) + "-" + string(cpu[1])
	f.settings("cpus: " + cores + "\n")

	busy := f.spawn(f.root, "queue", "--", "sh", "-c", "echo in >> log; while [ ! -e go ]; do sleep 0.05; done")
	until(t, "獨佔的開始", func() bool { return len(f.lines("log")) == 1 })
	out := f.spawn(f.root, "limit", "--", "sh", "-c", "grep Cpus_allowed_list /proc/self/status; exit 7").code(7)
	if want := "Cpus_allowed_list:\t" + string(cpu[1]) + "\n"; out != want {
		t.Errorf("能用的核心是 %q，要 %q", out, want)
	}
	f.docker(`echo "$@" > ` + f.root + "/args")
	f.spawn(f.root, "run", "--", "true").code(0)
	f.write("go", "")
	busy.code(0)
	if got := strings.Join(f.lines("args"), " "); !strings.Contains(got, "--cpuset-cpus "+cores) {
		t.Errorf("容器沒有限制核心：%s", got)
	}

	f.settings("cpus: 14\n")
	if out := f.spawn(f.root, "limit", "--", "true").code(2); !strings.Contains(out, "核心編號") {
		t.Errorf("只填一個數字沒有擋下來：%s", out)
	}
}

func (f *fixture) settings(text string) {
	f.t.Helper()
	dir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "cta")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "machine.yaml"), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// 例子 5：中斷或當掉，留下的子程序收掉之後位子才讓出來。
func TestSeatIsFreedAfterItsProcessesAreGone(t *testing.T) {
	for name, c := range map[string]struct {
		sig  syscall.Signal
		code int
	}{"中斷": {syscall.SIGTERM, 128 + int(syscall.SIGTERM)}, "當掉": {syscall.SIGKILL, -1}} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			// setsid：像瀏覽器那樣離開原本的行程群組
			p := f.spawn(f.root, "queue", "--", "sh", "-c", "setsid sh -c 'echo $$ >> pid; exec sleep 60' & sleep 60")
			until(t, "子程序開始", func() bool { return len(f.lines("pid")) == 1 })
			next := f.spawn(f.root, "queue", "--", "sh", "-c", "! grep -q sleep /proc/"+f.lines("pid")[0]+"/cmdline 2>/dev/null")
			until(t, "下一件排進來", func() bool { return tickets(t) == 2 })
			if err := p.Process.Signal(c.sig); err != nil {
				t.Fatal(err)
			}
			p.code(c.code)
			next.code(0)
			if n := tickets(t); n != 0 {
				t.Errorf("還留著 %d 張票", n)
			}
		})
	}
}

// 排隊時被中斷，不能擋住後面的。
func TestInterruptedWhileWaiting(t *testing.T) {
	f := newFixture(t)
	first := f.spawn(f.root, "queue", "--", "sh", "-c", "while [ ! -e go ]; do sleep 0.05; done")
	until(t, "第一件排進來", func() bool { return tickets(t) == 1 })
	second := f.spawn(f.root, "queue", "--", "touch", "ran")
	until(t, "第二件排進來", func() bool { return tickets(t) == 2 })
	if err := second.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	second.code(2)
	if n := tickets(t); n != 1 {
		t.Errorf("剩 %d 張票，要 1", n)
	}
	f.write("go", "")
	first.code(0)
	if _, err := os.Stat(filepath.Join(f.root, "ran")); err == nil {
		t.Error("被中斷的那件還是跑了")
	}
}

func TestCheckInsideASeat(t *testing.T) {
	f := newFixture(t)
	f.spawn(f.root, "queue", "--", "cta", "check").code(0)
	if out := f.spawn(f.root, "queue", "-share", "--", "cta", "check", "-again").code(2); !strings.Contains(out, "拿掉 -share") {
		t.Errorf("並行的位子裡跑了獨佔的工作：%s", out)
	}
	// 外層結束後才跑的，要自己排
	f.spawn(f.root, "queue", "--", "sh", "-c", "env | grep ^CTA_JOB= > job").code(0)
	_, job, _ := strings.Cut(f.lines("job")[0], "=")
	t.Setenv("CTA_JOB", job)
	f.spawn(f.root, "queue", "--", "sh", "-c", "exit 7").code(7)
}

func TestQueueStatusOnlyLooks(t *testing.T) {
	f := newFixture(t)
	expect := func(want ...string) {
		t.Helper()
		out := f.spawn(f.root, "queue", "status").code(0)
		if got := strings.Split(strings.TrimSpace(out), "\n"); !slices.EqualFunc(got, want, strings.HasSuffix) {
			t.Errorf("列出 %q，要 %q", got, want)
		}
	}
	none := "沒有工作在跑，也沒有人在等"
	expect(none)
	first := f.spawn(f.root, "queue", "--", "sh", "-c", "echo x > started; while [ ! -e go ]; do sleep 0.05; done")
	until(t, "第一件開始", func() bool { return len(f.lines("started")) == 1 })
	second := f.spawn(f.root, "queue", "--", "true")
	until(t, "第二件排進來", func() bool { return tickets(t) == 2 })
	expect("…），已跑 幾秒", "（true），還在等")
	f.write("go", "")
	first.code(0)
	second.code(0)
	expect(none)

	// 當掉的不算在跑，票留給下一件收
	dead := f.spawn(f.root, "queue", "--", "sleep", "30")
	until(t, "第三件排進來", func() bool { return tickets(t) == 1 })
	if err := dead.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	dead.code(-1)
	expect(none)
	if n := tickets(t); n != 1 {
		t.Errorf("status 動了隊伍，剩 %d 張票", n)
	}
	f.script("status", "echo 有跑到")
	if out := f.spawn(f.root, "queue", "--", "status").code(0); !strings.Contains(out, "有跑到") {
		t.Errorf("-- 後面的 status 該當成指令：%s", out)
	}
}
