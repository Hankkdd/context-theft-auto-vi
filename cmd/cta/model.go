package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"cta/internal/model"
	"cta/internal/quota"
)

func runModel(args []string, out, errOut io.Writer, now time.Time) (int, error) {
	fs := flag.NewFlagSet("model", flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() { fmt.Fprint(errOut, usage) }
	path := fs.String("config", "", "模型設定檔位置")
	if err := fs.Parse(args); err != nil {
		return 2, nil
	}
	if fs.NArg() > 1 {
		fmt.Fprint(errOut, usage)
		return 2, nil
	}
	cfg, err := model.Load(*path)
	if err != nil {
		return 2, err
	}
	jobs := strings.Join(cfg.JobNames(), "、")
	job := fs.Arg(0)
	candidates, found := cfg.Jobs[job]
	if fs.NArg() > 0 && !found {
		fmt.Fprintf(out, "找不到工作類型 %q。可用的工作類型：%s\n", job, jobs)
		return 2, nil
	}
	statuses := make(map[string]model.Status, len(cfg.Accounts))
	accounts := make(map[string]model.Account, len(cfg.Accounts))
	for _, account := range cfg.Accounts {
		reader, _ := quota.Lookup(account.Quota.Type)
		snapshot, err := reader(account.Quota.Path)
		if err != nil {
			fmt.Fprintf(errOut, "警告：%s 讀不到額度，當作正常（%s）\n", account.ID, err)
		}
		status := model.Assess(now, snapshot, account.Resets)
		if status.Stale > 0 {
			fmt.Fprintf(errOut, "警告：%s 的額度資料是 %s 前的\n", account.ID, status.Stale.Round(time.Minute))
		}
		statuses[account.ID], accounts[account.ID] = status, account
	}
	if !found {
		fmt.Fprintf(out, "工作類型：%s\n", jobs)
		printQuotas(out, now, cfg.Accounts, statuses)
		return 0, nil
	}

	result := model.Select(now, candidates, statuses)
	code := 0
	if len(result.Ranked) == 0 {
		fmt.Fprintln(out, "沒有可用的候選，設定的候選都已過期")
		code = 2
	} else {
		best := result.Ranked[0]
		if !best.Status.Recovery.IsZero() {
			fmt.Fprintf(out, "都快用完了，最早恢復：%s\n", blockedText(now, best.Status))
			code = 1
		}
		fmt.Fprintf(out, "用 %s 的 %s，強度 %s\n", best.Account, best.Model, best.Effort)
		fmt.Fprintf(out, "原因：%s；%s\n", statusText(now, best.Status), best.Why)
		params := struct {
			Provider string            `json:"providerInstanceId"`
			Model    string            `json:"model"`
			Options  map[string]string `json:"options"`
		}{best.Account, best.Model, map[string]string{accounts[best.Account].EffortOption: best.Effort}}
		data, err := json.Marshal(params)
		if err != nil {
			return 2, err
		}
		fmt.Fprintf(out, "派工參數：%s\n", data)
		for _, other := range result.Ranked[1:] {
			fmt.Fprintf(out, "其他候選 %s 的 %s（%s）：%s\n",
				other.Account, other.Model, other.Effort, otherReason(now, best, other))
		}
	}
	for _, expired := range result.Expired {
		fmt.Fprintf(out, "其他候選 %s 的 %s（%s）：已過期（有效至 %s）\n",
			expired.Account, expired.Model, expired.Effort, expired.Until)
	}
	return code, nil
}

func windowText(now time.Time, w quota.Window) string {
	label := fmt.Sprintf("%s 視窗", w.Length)
	switch w.Length {
	case 5 * time.Hour:
		label = "5 小時額度"
	case 7 * 24 * time.Hour:
		label = "本週額度"
	}
	if w.Reset.IsZero() {
		return fmt.Sprintf("%s還剩 %.1f%%，重置時間未知", label, 100-w.Used)
	}
	return fmt.Sprintf("%s還剩 %.1f%%，%s 重置", label, 100-w.Used, localTime(now, w.Reset))
}

func localTime(now, at time.Time) string {
	return at.In(now.Location()).Format("01/02 15:04")
}

func blockedText(now time.Time, status model.Status) string {
	var windows []string
	for _, w := range status.Blockers {
		windows = append(windows, fmt.Sprintf("%s（已用 %.1f%%）", windowText(now, w), w.Used))
	}
	return strings.Join(windows, "、") + "，預計 " + localTime(now, status.Recovery) + " 恢復可用"
}

func statusText(now time.Time, status model.Status) string {
	switch {
	case !status.Recovery.IsZero():
		return blockedText(now, status)
	case status.At.IsZero():
		return "額度未知，按正常排序"
	case status.Long.Length == 0:
		return "額度" + status.Class.String()
	}
	explanation := status.Class.String()
	if status.Class == model.Surplus {
		explanation = "用不完會浪費"
	}
	return windowText(now, status.Long) + "，" + explanation
}

func otherReason(now time.Time, best, other model.Choice) string {
	switch {
	case !best.Status.Recovery.IsZero() && other.Status.Recovery.After(best.Status.Recovery):
		return blockedText(now, other.Status) + "，恢復較晚"
	case best.Status.Recovery.IsZero() && !other.Status.Recovery.IsZero():
		return blockedText(now, other.Status)
	case best.Status.Class != other.Status.Class:
		return statusText(now, other.Status) + "，額度分類順位較低"
	case best.Status.Class == model.Surplus && best.Rank != other.Rank:
		return "額度用不完，先用排前面的"
	case other.Cost == nil && best.Cost != nil:
		return "未設定相對花費"
	case other.Cost != nil && best.Cost != nil && *other.Cost > *best.Cost:
		return fmt.Sprintf("相對花費較高（%g）", *other.Cost)
	case best.Status.Margin != other.Status.Margin:
		return fmt.Sprintf("額度餘裕較少（%+.1f 個百分點）", other.Status.Margin)
	default:
		return "設定檔順序較後"
	}
}

func printQuotas(out io.Writer, now time.Time, accounts []model.Account, statuses map[string]model.Status) {
	for _, account := range accounts {
		status := statuses[account.ID]
		fmt.Fprintf(out, "%s：%s", account.ID, status.Class)
		if len(status.Windows) == 0 {
			fmt.Fprint(out, "，額度未知")
		}
		for _, w := range status.Windows {
			fmt.Fprintf(out, "，%s", windowText(now, w))
		}
		if !status.Recovery.IsZero() {
			fmt.Fprintf(out, "，%s", blockedText(now, status))
		}
		fmt.Fprintln(out)
	}
}
