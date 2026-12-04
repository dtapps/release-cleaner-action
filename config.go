package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

const defaultConfigPath = ".github/release-cleaner.yml"

// fileConfig 对应配置文件（全局部分或 modes 下的模式部分）；指针为 nil 表示未设置。
type fileConfig struct {
	Keep         *int                   `yaml:"keep"`
	Days         *int                   `yaml:"days"`
	Regex        *string                `yaml:"regex"`
	Protect      *string                `yaml:"protect"`
	DeleteGitTag *bool                  `yaml:"delete_git_tag"`
	DryRun       *bool                  `yaml:"dry_run"`
	Modes        map[string]*fileConfig `yaml:"modes"`
}

func (c *fileConfig) keepString() string {
	if c == nil || c.Keep == nil {
		return ""
	}
	return strconv.Itoa(*c.Keep)
}

func (c *fileConfig) daysString() string {
	if c == nil || c.Days == nil {
		return ""
	}
	return strconv.Itoa(*c.Days)
}

func (c *fileConfig) regexString() string {
	if c == nil || c.Regex == nil {
		return ""
	}
	return *c.Regex
}

func (c *fileConfig) protectString() string {
	if c == nil || c.Protect == nil {
		return ""
	}
	return *c.Protect
}

func (c *fileConfig) deleteTagString() string {
	if c == nil || c.DeleteGitTag == nil {
		return ""
	}
	return strconv.FormatBool(*c.DeleteGitTag)
}

func (c *fileConfig) dryRunString() string {
	if c == nil || c.DryRun == nil {
		return ""
	}
	return strconv.FormatBool(*c.DryRun)
}

// loadConfigFile 读取 YAML 配置文件；默认路径不存在时返回空配置，显式指定的路径不存在时报错。
func loadConfigFile(path string, explicit bool) (*fileConfig, error) {
	if path == "" {
		return &fileConfig{}, nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- 路径来自 Action config_file 参数，属预期功能输入
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			return &fileConfig{}, nil
		}
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	var cfg fileConfig
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}
	return &cfg, nil
}

// lookupEnvNonEmpty 返回环境变量的非空值，未设置或为空时返回 false。
func lookupEnvNonEmpty(key string) (string, bool) {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value, true
	}
	return "", false
}

// resolveParam 按 with 参数 > mode 细分配置 > 全局配置 > 默认值 的优先级解析参数，返回取值和来源。
func resolveParam(key, fallback, modeValue, globalValue string) (string, string) {
	if value, ok := lookupEnvNonEmpty(key); ok {
		return value, "ci"
	}
	if modeValue != "" {
		return modeValue, "mode 配置"
	}
	if globalValue != "" {
		return globalValue, "全局配置"
	}
	return fallback, "默认值"
}

// parseBoolString 解析布尔参数字符串。
func parseBoolString(name, value string) (bool, error) {
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("参数 %s 必须是布尔值，当前值: %q", name, value)
	}
	return parsed, nil
}
