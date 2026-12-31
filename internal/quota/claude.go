package quota

import (
	"encoding/json"
	"errors"
	"os"
	"time"
)

type claudeWindow struct {
	Used    *float64  `json:"utilization"`
	Precise *float64  `json:"utilization_precise"`
	Reset   time.Time `json:"resets_at"`
}

func readClaude(path string) (Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return Snapshot{}, errors.New("無法開啟 Claude 額度檔")
	}
	defer f.Close()
	var file struct {
		Cache struct {
			At   int64 `json:"fetchedAtMs"`
			Data struct {
				Short claudeWindow `json:"five_hour"`
				Long  claudeWindow `json:"seven_day"`
			} `json:"utilization"`
		} `json:"cachedUsageUtilization"`
	}
	if err := json.NewDecoder(f).Decode(&file); err != nil || file.Cache.At <= 0 {
		// 檔案有額度以外的私人資料，解碼錯誤也可能帶出原文。
		return Snapshot{}, errors.New("Claude 額度資料缺少有效的時間或格式有誤")
	}
	s := Snapshot{At: time.UnixMilli(file.Cache.At)}
	for i, raw := range []claudeWindow{file.Cache.Data.Short, file.Cache.Data.Long} {
		used := raw.Precise
		if used == nil {
			used = raw.Used
		}
		w, err := window([]time.Duration{5 * time.Hour, 7 * 24 * time.Hour}[i], used, raw.Reset)
		if err != nil {
			return Snapshot{}, err
		}
		s.Windows = append(s.Windows, w)
	}
	return s, nil
}
