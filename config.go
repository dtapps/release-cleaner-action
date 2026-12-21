package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dtapps/release-cleaner-action/pkg/cleaner"
	"gopkg.in/yaml.v3"
)

const (
	defaultConfigPath    = ".github/release-cleaner.yml"
	defaultConfigPathAlt = ".github/release-cleaner.yaml"
)

// defaultConfigFile 返回未传 config_file 时读取的默认配置文件：优先 .yml，其次 .yaml，都不存在时按 .yml 处理（缺失时忽略）。
func defaultConfigFile() string {
	if _, err := os.Stat(defaultConfigPath); err == nil {
		return defaultConfigPath
	}
	if _, err := os.Stat(defaultConfigPathAlt); err == nil {
		return defaultConfigPathAlt
	}
	return defaultConfigPath
}

// fileConfig 对应配置文件（全局部分或 modes 下的模式部分）；指针为 nil 表示未设置。
// prefix 只在全局部分生效，modes 下设置会在参数校验时报错。
type fileConfig struct {
	Keep         *int                   `yaml:"keep"`
	Days         *int                   `yaml:"days"`
	Regex        *string                `yaml:"regex"`
	Protect      *string                `yaml:"protect"`
	Prefix       *string                `yaml:"prefix"`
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

func (c *fileConfig) prefixString() string {
	if c == nil || c.Prefix == nil {
		return ""
	}
	return *c.Prefix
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

// loadConfigFile 读取 YAML 配置文件；文件不存在时返回空配置（配置文件是可选的）。
func loadConfigFile(path string) (*fileConfig, error) {
	if path == "" {
		return &fileConfig{}, nil
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yml", ".yaml":
	default:
		return nil, fmt.Errorf("配置文件 %s 只支持 .yml 或 .yaml 格式", path)
	}
	data, err := os.ReadFile(path) // #nosec G304 -- 路径来自 Action config_file 参数，属预期功能输入
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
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

// settings 汇总一次运行解析后的全部入参。
type settings struct {
	mode           string
	keep           int
	days           int
	regexPattern   string
	protectPattern string
	prefix         string
	deleteTag      bool
	dryRun         bool
	configFile     string
	apiEndpoint    string
	token          string
	slug           string
	sources        map[string]string
}

// readSettings 读取 Action 入参与配置文件，按 with 参数 > mode 配置 > 全局配置 > 默认值 的优先级合并并校验。
func readSettings() (settings, error) {
	s := settings{sources: map[string]string{}}
	var errs []string

	s.apiEndpoint = strings.TrimRight(getEnv("GITHUB_API_URL", "https://api.github.com"), "/")
	s.token = getEnv("INPUT_TOKEN", os.Getenv("GITHUB_TOKEN"))
	s.slug = os.Getenv("GITHUB_REPOSITORY")

	// 未传 config_file 时读取默认配置文件：优先 .yml，其次 .yaml；都不存在时不报错。
	if s.configFile = getEnv("INPUT_CONFIG_FILE", ""); s.configFile == "" {
		s.configFile = defaultConfigFile()
		s.sources["config_file"] = "默认值"
	} else {
		s.sources["config_file"] = "ci"
	}
	cfgFile, err := loadConfigFile(s.configFile)
	if err != nil {
		return settings{}, err
	}

	s.mode = getEnv("INPUT_MODE", cleaner.ModeByCount)
	if _, ok := lookupEnvNonEmpty("INPUT_MODE"); ok {
		s.sources["mode"] = "ci"
	} else {
		s.sources["mode"] = "默认值"
	}
	for name := range cfgFile.Modes {
		switch name {
		case cleaner.ModeByCount, cleaner.ModeByDays, cleaner.ModeByCountDays, cleaner.ModeRegex:
		default:
			errs = append(errs, fmt.Sprintf("配置文件 modes 包含未知模式 %q（仅支持 by_count / by_days / by_count_days / regex）", name))
		}
	}
	modeSection := cfgFile.Modes[s.mode]

	var keepValue, daysValue, deleteTagValue, dryRunValue string
	keepValue, s.sources["keep"] = resolveParam("INPUT_KEEP", "5", modeSection.keepString(), cfgFile.keepString())
	daysValue, s.sources["days"] = resolveParam("INPUT_DAYS", "30", modeSection.daysString(), cfgFile.daysString())
	s.regexPattern, s.sources["regex"] = resolveParam("INPUT_REGEX", "", modeSection.regexString(), cfgFile.regexString())
	s.protectPattern, s.sources["protect"] = resolveParam("INPUT_PROTECT", `^(v\d+\.\d+\.\d+|latest|stable)$`, modeSection.protectString(), cfgFile.protectString())
	// prefix 只支持全局配置，不参与 mode 细分覆盖。
	s.prefix, s.sources["prefix"] = resolveParam("INPUT_PREFIX", "", "", cfgFile.prefixString())
	if modeSection != nil && modeSection.Prefix != nil {
		errs = append(errs, "配置文件 modes 下不支持 prefix，请写在全局配置顶层")
	}
	deleteTagValue, s.sources["delete_git_tag"] = resolveParam("INPUT_DELETE_GIT_TAG", "false", modeSection.deleteTagString(), cfgFile.deleteTagString())
	dryRunValue, s.sources["dry_run"] = resolveParam("INPUT_DRY_RUN", "true", modeSection.dryRunString(), cfgFile.dryRunString())

	keep, keepErr := strconv.Atoi(keepValue)
	days, daysErr := strconv.Atoi(daysValue)
	deleteTag, deleteTagErr := parseBoolString("delete_git_tag", deleteTagValue)
	dryRun, dryRunErr := parseBoolString("dry_run", dryRunValue)

	if s.token == "" {
		errs = append(errs, "缺少必要参数 token（GitHub Actions 中通过 with.token 传入，默认为 github.token）")
	}
	if s.slug == "" {
		errs = append(errs, "缺少必要环境变量 GITHUB_REPOSITORY（GitHub Actions 自动注入）")
	}
	owner, repo, validSlug := strings.Cut(s.slug, "/")
	if !validSlug || owner == "" || repo == "" || strings.Contains(repo, "/") {
		errs = append(errs, fmt.Sprintf("环境变量 GITHUB_REPOSITORY 必须是 owner/repo 格式，当前值: %q", s.slug))
	}
	if keepErr != nil || keep < 0 {
		errs = append(errs, fmt.Sprintf("参数 keep 必须是非负整数，当前值: %q", keepValue))
	}
	if daysErr != nil || days < 0 {
		errs = append(errs, fmt.Sprintf("参数 days 必须是非负整数，当前值: %q", daysValue))
	}
	switch s.mode {
	case cleaner.ModeByCount, cleaner.ModeByDays, cleaner.ModeByCountDays, cleaner.ModeRegex:
	default:
		errs = append(errs, fmt.Sprintf("参数 mode 必须是 by_count / by_days / by_count_days / regex，当前值: %q", s.mode))
	}
	if s.mode == cleaner.ModeRegex && s.regexPattern == "" {
		errs = append(errs, "参数 mode=regex 时必须提供 regex")
	}
	if deleteTagErr != nil {
		errs = append(errs, deleteTagErr.Error())
	}
	if dryRunErr != nil {
		errs = append(errs, dryRunErr.Error())
	}

	if len(errs) > 0 {
		return settings{}, fmt.Errorf("参数校验失败:\n  - %s", strings.Join(errs, "\n  - "))
	}

	s.keep, s.days, s.deleteTag, s.dryRun = keep, days, deleteTag, dryRun
	return s, nil
}

// printSettings 在开始执行前打印解析后的输入参数，便于排查流水线配置。
func printSettings(w io.Writer, s settings) {
	_, _ = fmt.Fprintln(w, "输入参数:")
	_, _ = fmt.Fprintf(w, "  config_file=%s（配置文件，%s）\n", s.configFile, s.sources["config_file"])
	_, _ = fmt.Fprintf(w, "  mode=%s（清理模式，%s）\n", s.mode, s.sources["mode"])
	_, _ = fmt.Fprintf(w, "  keep=%d（保留数量，%s）\n", s.keep, s.sources["keep"])
	_, _ = fmt.Fprintf(w, "  days=%d（保留天数，%s）\n", s.days, s.sources["days"])
	_, _ = fmt.Fprintf(w, "  regex=%s（删除匹配正则，%s）\n", s.regexPattern, s.sources["regex"])
	_, _ = fmt.Fprintf(w, "  protect=%s（保护名单正则，%s）\n", s.protectPattern, s.sources["protect"])
	_, _ = fmt.Fprintf(w, "  prefix=%s（版本名称前缀，%s）\n", s.prefix, s.sources["prefix"])
	_, _ = fmt.Fprintf(w, "  delete_git_tag=%t（是否清理 Git Tag，%s）\n", s.deleteTag, s.sources["delete_git_tag"])
	_, _ = fmt.Fprintf(w, "  dry_run=%t（预演模式，%s）\n", s.dryRun, s.sources["dry_run"])
	_, _ = fmt.Fprintf(w, "  api_endpoint=%s（API 地址）\n", s.apiEndpoint)
	_, _ = fmt.Fprintf(w, "  repository=%s（目标仓库）\n", s.slug)
	_, _ = fmt.Fprintf(w, "  token=%s（访问令牌）\n", secretStatus(s.token))
}

// secretStatus 只暴露敏感值是否已设置。
func secretStatus(value string) string {
	if value == "" {
		return "(未设置)"
	}
	return "******"
}

// getEnv 读取环境变量，值为空时返回默认值。
func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
