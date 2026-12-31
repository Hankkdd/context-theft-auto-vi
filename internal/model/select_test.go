package model

import (
	"testing"
	"time"

	"cta/internal/quota"
)

var now = time.Date(2026, 12, 26, 20, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))

func snapshot(short, long float64, shortLeft, longLeft time.Duration) quota.Snapshot {
	return quota.Snapshot{At: now.Add(-time.Hour), Windows: []quota.Window{
		{Length: 5 * time.Hour, Used: short, Reset: now.Add(shortLeft)},
		{Length: 168 * time.Hour, Used: long, Reset: now.Add(longLeft)},
	}}
}

func TestSelectRanking(t *testing.T) {
	a := Candidate{Accounts: []string{"a"}, Cost: new(1.0)}
	b := Candidate{Accounts: []string{"b"}, Cost: new(2.0)}
	tests := []struct {
		name  string
		a, b  quota.Snapshot
		first string
	}{
		{"餘裕分類優先於花費", snapshot(20, 40, time.Hour, 96*time.Hour), snapshot(20, 19, time.Hour, 12*time.Hour), "b"},
		{"先比花費再比餘裕", snapshot(20, 40, time.Hour, 96*time.Hour), snapshot(20, 20, time.Hour, 120*time.Hour), "a"},
		{"短視窗門檻", snapshot(85, 0, time.Hour, time.Hour), snapshot(20, 30, time.Hour, 120*time.Hour), "b"},
		{"長視窗門檻", snapshot(20, 95, time.Hour, time.Hour), snapshot(20, 30, time.Hour, 120*time.Hour), "b"},
		{"未知額度按正常排序", quota.Snapshot{}, snapshot(20, 50, time.Hour, 162*time.Hour), "a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statuses := map[string]Status{"a": Assess(now, tt.a, nil), "b": Assess(now, tt.b, nil)}
			got := Select(now, []Candidate{a, b}, statuses)
			if got.Ranked[0].Account != tt.first {
				t.Fatalf("選到 %s，應選 %s", got.Ranked[0].Account, tt.first)
			}
		})
	}
}

func TestSelectTies(t *testing.T) {
	a := Candidate{Accounts: []string{"a"}}
	b := Candidate{Accounts: []string{"b", "c"}, Cost: new(2.0)}
	statuses := map[string]Status{"a": {Class: Normal, Margin: 10}, "b": {Class: Normal}, "c": {Class: Normal}}
	first := func() string { return Select(now, []Candidate{a, b}, statuses).Ranked[0].Account }
	if got := first(); got != "b" {
		t.Fatalf("有成本的依帳號順序優先，選到 %s", got)
	}
	a.Cost = b.Cost
	if got := first(); got != "a" {
		t.Fatalf("同花費時先比餘裕，選到 %s", got)
	}
	statuses["a"] = statuses["b"]
	if got := first(); got != "a" {
		t.Fatalf("同花費同餘裕依候選順序，選到 %s", got)
	}
}

func TestSurplusUsesBestFirst(t *testing.T) {
	best := Candidate{Accounts: []string{"a"}, Model: "best", Cost: new(2.0)}
	cheap := Candidate{Accounts: []string{"a"}, Model: "cheap", Cost: new(1.0)}
	for class, want := range map[Class]string{Surplus: "best", Normal: "cheap", Tight: "cheap"} {
		got := Select(now, []Candidate{best, cheap}, map[string]Status{"a": {Class: class}}).Ranked[0].Model
		if got != want {
			t.Errorf("額度%s時選到 %s，應選 %s", class, got, want)
		}
	}
}

func TestUntilIncludesLocalDate(t *testing.T) {
	candidates := []Candidate{{Accounts: []string{"a"}, Until: "2026-12-26"}}
	atEndOfDay := now.Add(4*time.Hour - time.Nanosecond)
	got := Select(atEndOfDay, candidates, nil)
	if len(got.Ranked) != 1 {
		t.Fatalf("有效日期當晚不可用：%+v", got)
	}
	got = Select(atEndOfDay.Add(time.Nanosecond), candidates, nil)
	if len(got.Ranked) != 0 || len(got.Expired) != 1 {
		t.Fatalf("隔天應過期：%+v", got)
	}
}

func TestAssessResets(t *testing.T) {
	raw := snapshot(85, 95, 3*time.Hour, 24*time.Hour)
	future := now.Add(30 * time.Minute)
	status := Assess(now, raw, []time.Time{future, now.Add(48 * time.Hour), raw.At.Add(-time.Second)})
	if status.Windows[0].Reset != raw.Windows[0].Reset || status.Long.Reset != future || len(status.Blockers) != 2 {
		t.Fatalf("未來的人工作業只應改長視窗時間：%+v", status)
	}
	status = Assess(future, raw, []time.Time{future})
	if status.Windows[0].Used != 0 || status.Long.Used != 0 || len(status.Blockers) != 0 || status.Long.Reset != raw.Windows[1].Reset {
		t.Fatalf("人工重置後應清零並保留已知重置時間：%+v", status)
	}
	raw.Windows[1].Reset = time.Time{}
	status = Assess(future, raw, []time.Time{future})
	if status.Long.Reset != future.Add(raw.Windows[1].Length) {
		t.Fatalf("人工重置後時間未知應補一個完整視窗：%+v", status)
	}
	raw.Windows[0].Reset = now
	status = Assess(now, raw, nil)
	if status.Windows[0].Used != 0 || status.Windows[0].Reset != now.Add(5*time.Hour) {
		t.Fatalf("快取的重置時間到了應清零：%+v", status)
	}
}

func TestAssessAgeAndMargin(t *testing.T) {
	raw := snapshot(0, 35, time.Hour, 84*time.Hour)
	raw.At = now.Add(-6 * time.Hour)
	if s := Assess(now, raw, nil); s.Margin != 15 || s.Class != Surplus || s.Stale != 0 {
		t.Fatalf("分類或時間邊界有誤：%+v", s)
	}
	raw.At = raw.At.Add(-time.Nanosecond)
	raw.Windows[1].Used = 65
	if s := Assess(now, raw, nil); s.Margin != -15 || s.Class != Tight || s.Stale != 6*time.Hour+time.Nanosecond {
		t.Fatalf("分類或時間邊界有誤：%+v", s)
	}
	raw.Windows[1].Reset = time.Time{}
	if s := Assess(now, raw, nil); s.Class != Normal {
		t.Fatalf("未知重置時間應為正常：%+v", s)
	}
}

func TestFallbackWaitsForBothWindows(t *testing.T) {
	statuses := map[string]Status{
		"a": Assess(now, snapshot(99, 99, time.Hour, 9*time.Hour), nil),
		"b": Assess(now, snapshot(99, 60, 2*time.Hour, 9*time.Hour), nil),
	}
	got := Select(now, []Candidate{{Accounts: []string{"a", "b"}}}, statuses).Ranked[0]
	if got.Account != "b" || got.Status.Recovery != now.Add(2*time.Hour) {
		t.Fatalf("應等所有受限視窗恢復：%+v", got)
	}
}
