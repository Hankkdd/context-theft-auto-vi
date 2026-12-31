package model

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cta/internal/quota"
	"go.yaml.in/yaml/v3"
)

type Config struct {
	Accounts []Account              `yaml:"accounts"`
	Jobs     map[string][]Candidate `yaml:"jobs"`
}

type Account struct {
	ID           string      `yaml:"id"`
	EffortOption string      `yaml:"effort_option"`
	Quota        QuotaConfig `yaml:"quota"`
	Resets       []time.Time `yaml:"resets"`
}

type QuotaConfig struct {
	Type string `yaml:"type"`
	Path string `yaml:"path"`
}

type Candidate struct {
	Accounts []string `yaml:"accounts"`
	Model    string   `yaml:"model"`
	Effort   string   `yaml:"effort"`
	Cost     *float64 `yaml:"cost"`
	Why      string   `yaml:"why"`
	Until    string   `yaml:"until"`
}

func Load(path string) (*Config, error) {
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		path = filepath.Join(dir, "cta", "models.yaml")
	}
	path, err := expandHome(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var c Config
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: 設定檔只能有一份 YAML 文件", path)
	}
	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &c, nil
}

func expandHome(path string) (string, error) {
	relative, ok := strings.CutPrefix(path, "~/")
	if !ok {
		return path, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, relative), nil
}

func (c *Config) JobNames() []string {
	names := make([]string, 0, len(c.Jobs))
	for name := range c.Jobs {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (c *Config) validate() error {
	if len(c.Accounts) == 0 || len(c.Jobs) == 0 {
		return errors.New("accounts 和 jobs 都至少要有一項")
	}
	ids := make(map[string]bool, len(c.Accounts))
	for i := range c.Accounts {
		a := &c.Accounts[i]
		if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.EffortOption) == "" ||
			strings.TrimSpace(a.Quota.Type) == "" || strings.TrimSpace(a.Quota.Path) == "" {
			return fmt.Errorf("accounts 第 %d 項需要 id、effort_option、quota.type 和 quota.path", i+1)
		}
		if ids[a.ID] {
			return fmt.Errorf("帳號 %q 重複", a.ID)
		}
		ids[a.ID] = true
		if _, ok := quota.Lookup(a.Quota.Type); !ok {
			return fmt.Errorf("帳號 %q 的 quota.type %q 未知", a.ID, a.Quota.Type)
		}
		path, err := expandHome(a.Quota.Path)
		if err != nil {
			return err
		}
		a.Quota.Path = path
		for _, reset := range a.Resets {
			if reset.IsZero() {
				return fmt.Errorf("帳號 %q 的 resets 需要有效的重置時間", a.ID)
			}
		}
	}
	for _, name := range c.JobNames() {
		if strings.TrimSpace(name) == "" || len(c.Jobs[name]) == 0 {
			return fmt.Errorf("工作 %q 需要名稱和至少一個候選", name)
		}
		for i, entry := range c.Jobs[name] {
			if err := entry.validate(ids); err != nil {
				return fmt.Errorf("工作 %q 第 %d 個候選：%w", name, i+1, err)
			}
		}
	}
	return nil
}

func (c Candidate) validate(ids map[string]bool) error {
	if len(c.Accounts) == 0 || strings.TrimSpace(c.Model) == "" ||
		strings.TrimSpace(c.Effort) == "" || strings.TrimSpace(c.Why) == "" {
		return errors.New("需要 accounts、model、effort 和 why")
	}
	for _, id := range c.Accounts {
		if !ids[id] {
			return fmt.Errorf("找不到帳號 %q", id)
		}
	}
	if c.Cost != nil && (*c.Cost < 0 || math.IsNaN(*c.Cost) || math.IsInf(*c.Cost, 0)) {
		return errors.New("cost 必須是有限的非負數")
	}
	if c.Until != "" {
		if _, err := time.Parse(time.DateOnly, c.Until); err != nil {
			return errors.New("until 要用 YYYY-MM-DD")
		}
	}
	return nil
}
