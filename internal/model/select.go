// Package model 用固定規則挑派工的帳號、模型和強度。
package model

import (
	"cmp"
	"math"
	"slices"
	"time"

	"cta/internal/quota"
)

const (
	// 留一段額度給長工作收尾，較短的視窗也比較快補回來。
	shortLimit = 85
	longLimit  = 95
	longWindow = 24 * time.Hour

	// 跟均勻使用的速度差得夠多，才值得為了額度改派。
	marginThreshold = 15

	// 額度快取超過一個常見的短視窗時，要讓派工的人看得出來。
	staleAfter = 6 * time.Hour
)

type Class int

const (
	Tight Class = iota - 1
	Normal
	Surplus
)

func (c Class) String() string {
	return [...]string{"吃緊", "正常", "用不完"}[c+1]
}

type Status struct {
	At       time.Time
	Windows  []quota.Window
	Blockers []quota.Window
	Recovery time.Time
	Long     quota.Window
	Margin   float64
	Class    Class
	Stale    time.Duration
}

func Assess(now time.Time, s quota.Snapshot, resets []time.Time) Status {
	status := Status{At: s.At, Class: Normal}
	if !s.At.IsZero() && now.Sub(s.At) > staleAfter {
		status.Stale = now.Sub(s.At)
	}
	for _, raw := range s.Windows {
		w := currentWindow(now, s.At, raw, resets)
		status.Windows = append(status.Windows, w)
		limit := shortLimit
		if w.Length >= longWindow {
			limit = longLimit
			var margin float64
			if !w.Reset.IsZero() {
				margin = 100 - w.Used - 100*min(1, max(0, float64(w.Reset.Sub(now))/float64(w.Length)))
			}
			if status.Long.Length == 0 || margin < status.Margin {
				status.Long, status.Margin = w, margin
			}
		}
		if w.Used >= float64(limit) {
			status.Blockers = append(status.Blockers, w)
			recovery := w.Reset
			if recovery.IsZero() {
				recovery = now.Add(w.Length)
			}
			if recovery.After(status.Recovery) {
				status.Recovery = recovery
			}
		}
	}
	switch {
	case status.Margin >= marginThreshold:
		status.Class = Surplus
	case status.Margin <= -marginThreshold:
		status.Class = Tight
	}
	return status
}

func currentWindow(now, at time.Time, w quota.Window, manual []time.Time) quota.Window {
	var elapsed, upcoming time.Time
	if !w.Reset.IsZero() && !w.Reset.After(now) {
		elapsed = w.Reset
		w.Reset = time.Time{}
	}
	for _, reset := range manual {
		if reset.After(now) {
			if w.Length >= longWindow && (upcoming.IsZero() || reset.Before(upcoming)) {
				upcoming = reset
			}
		} else if !reset.Before(at) && reset.After(elapsed) {
			elapsed = reset
		}
	}
	if !elapsed.IsZero() {
		w.Used = 0
		if w.Reset.IsZero() {
			w.Reset = elapsed.Add(w.Length)
		}
	}
	if !upcoming.IsZero() && (w.Reset.IsZero() || upcoming.Before(w.Reset)) {
		w.Reset = upcoming
	}
	return w
}

type Choice struct {
	Candidate
	Rank    int // 在設定檔裡排第幾，越前面做得越好
	Account string
	Status  Status
}

type Selection struct {
	Ranked  []Choice
	Expired []Choice
}

func Select(now time.Time, candidates []Candidate, statuses map[string]Status) Selection {
	var result Selection
	today := now.Format(time.DateOnly)
	for rank, c := range candidates {
		for _, id := range c.Accounts {
			choice := Choice{Candidate: c, Rank: rank, Account: id, Status: statuses[id]}
			if c.Until != "" && c.Until < today {
				result.Expired = append(result.Expired, choice)
			} else {
				result.Ranked = append(result.Ranked, choice)
			}
		}
	}
	slices.SortStableFunc(result.Ranked, compare)
	return result
}

func compare(a, b Choice) int {
	if order := a.Status.Recovery.Compare(b.Status.Recovery); order != 0 {
		// 可用的恢復時間是零值，排在需要等的前面。
		return order
	}
	if order := cmp.Compare(b.Status.Class, a.Status.Class); order != 0 {
		return order
	}
	// 用不完的額度重置就沒了，省下來沒有意義，直接用最好的
	if a.Status.Class == Surplus && a.Rank != b.Rank {
		return cmp.Compare(a.Rank, b.Rank)
	}
	cost := func(c Choice) float64 {
		if c.Cost == nil {
			return math.Inf(1)
		}
		return *c.Cost
	}
	if order := cmp.Compare(cost(a), cost(b)); order != 0 {
		return order
	}
	return cmp.Compare(b.Status.Margin, a.Status.Margin)
}
