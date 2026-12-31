package queue

import (
	"testing"
	"time"
)

func TestFits(t *testing.T) {
	alone, shared := ticket{}, ticket{Job: Job{Shared: true}}
	for _, c := range []struct {
		name  string
		job   Job
		ahead []ticket
		want  bool
	}{
		{"沒人", Job{}, nil, true},
		{"獨佔等獨佔", Job{}, []ticket{alone}, false},
		{"獨佔等並行", Job{}, []ticket{shared}, false},
		{"並行可以兩件", Job{Shared: true}, []ticket{shared}, true},
		{"並行的第三件要等", Job{Shared: true}, []ticket{shared, shared}, false},
		{"並行等獨佔", Job{Shared: true}, []ticket{alone}, false},
		{"並行不能超過排隊中的獨佔", Job{Shared: true}, []ticket{shared, alone}, false},
	} {
		if got := fits(c.job, c.ahead); got != c.want {
			t.Errorf("%s：%v，要 %v", c.name, got, c.want)
		}
	}
}

func TestDescribe(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got := describe([]ticket{
		{Job: Job{Name: "demo w145", Started: now.Add(-3*time.Minute - 20*time.Second)}},
		{Job: Job{Name: "other"}},
	}, now)
	if want := "前面 2 件：demo w145，已跑 3 分鐘；other，還在等"; got != want {
		t.Errorf("%q，要 %q", got, want)
	}
}
