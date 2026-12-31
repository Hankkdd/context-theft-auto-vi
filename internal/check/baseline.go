package check

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// :行:欄、:行-行，以及後面沒有欄號的 :行:（golangci-lint 的 dupl 就這樣印）
	colonPosition = regexp.MustCompile(`:\d+(?:[:-]\d+\b|(:(?:\s|$)))`)
	// 後面要接空白或標點，才不會把日期之類的吃掉一半
	lineRange = regexp.MustCompile(`(^|\s)\d+-\d+($|[\s,.:;)])`)
	// 前後貼著英數或底線的是名稱的一部分，例如 v3
	number = regexp.MustCompile(`[0-9A-Za-z_]+`)
)

// problem 是拿掉位置後的一行：key 裡的獨立數字換成 #，數字另外照順序記。
type problem struct {
	line string
	key  string
	nums []string
}

func parse(line string) problem {
	p := problem{line: line}
	s := colonPosition.ReplaceAllString(line, "$1")
	s = lineRange.ReplaceAllString(s, "$1$2")
	p.key = number.ReplaceAllStringFunc(s, func(word string) string {
		if strings.Trim(word, "0123456789") != "" {
			return word
		}
		p.nums = append(p.nums, strings.TrimLeft(word, "0"))
		return "#"
	})
	return p
}

// within 回傳 p 的每個數字是不是都沒有超過 base 的。兩者的 key 要相同。
func (p problem) within(base problem) bool {
	return slices.EqualFunc(p.nums, base.nums, func(a, b string) bool {
		// 去掉前導零的數字字串：先比長度再比字面，多大都不會溢位
		return len(a) < len(b) || len(a) == len(b) && a <= b
	})
}

// compare 回傳 out 裡超出基準的行，和基準裡已經對不到問題的行。
// 一行基準只能抵一個問題，並讓抵得掉的問題越多越好，貼上印出的行才一定會過。
func compare(accepted []string, out string) (fresh, stale []string) {
	base := map[string][]int{}
	var known, found []problem
	for i, line := range accepted {
		p := parse(line)
		known = append(known, p)
		base[p.key] = append(base[p.key], i)
	}
	for line := range strings.Lines(out) {
		if line = strings.TrimSpace(line); line != "" {
			found = append(found, parse(line))
		}
	}

	owner := make([]int, len(known)) // 基準第幾行抵了哪個問題，-1 是還沒用
	for i := range owner {
		owner[i] = -1
	}
	matched := make([]bool, len(found))
	// 先配一模一樣的，多出來的那個才會是真正變動的行
	for i, p := range found {
		for _, j := range base[p.key] {
			if owner[j] < 0 && slices.Equal(p.nums, known[j].nums) {
				owner[j], matched[i] = i, true
				break
			}
		}
	}
	var assign func(i int, seen map[int]bool) bool
	assign = func(i int, seen map[int]bool) bool {
		for _, j := range base[found[i].key] {
			if seen[j] || !found[i].within(known[j]) {
				continue
			}
			seen[j] = true
			if owner[j] < 0 || assign(owner[j], seen) {
				owner[j] = i
				return true
			}
		}
		return false
	}
	for i, p := range found {
		if !matched[i] && !assign(i, map[int]bool{}) {
			fresh = append(fresh, p.line)
		}
	}
	for j, i := range owner {
		if i < 0 {
			stale = append(stale, known[j].line)
		}
	}
	return fresh, stale
}
