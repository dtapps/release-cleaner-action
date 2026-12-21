package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveParamPriority(t *testing.T) {
	t.Run("ci wins", func(t *testing.T) {
		t.Setenv("INPUT_TEST", "ci")
		value, source := resolveParam("INPUT_TEST", "fallback", "mode", "global")
		if value != "ci" || source != "ci" {
			t.Fatalf("resolveParam() = %q, %q; want ci, ci", value, source)
		}
	})
	t.Run("mode section wins over global", func(t *testing.T) {
		t.Setenv("INPUT_TEST", "") // 空值视为未设置，回退到配置文件优先级
		value, source := resolveParam("INPUT_TEST", "fallback", "mode", "global")
		if value != "mode" || source != "mode 配置" {
			t.Fatalf("resolveParam() = %q, %q; want mode, mode 配置", value, source)
		}
	})
	t.Run("global wins over default", func(t *testing.T) {
		value, source := resolveParam("INPUT_TEST", "fallback", "", "global")
		if value != "global" || source != "全局配置" {
			t.Fatalf("resolveParam() = %q, %q; want global, 全局配置", value, source)
		}
	})
	t.Run("fallback", func(t *testing.T) {
		value, source := resolveParam("INPUT_TEST", "fallback", "", "")
		if value != "fallback" || source != "默认值" {
			t.Fatalf("resolveParam() = %q, %q; want fallback, 默认值", value, source)
		}
	})
}

func TestLoadConfigFile(t *testing.T) {
	t.Run("empty path returns empty config", func(t *testing.T) {
		cfg, err := loadConfigFile("")
		if err != nil {
			t.Fatalf("loadConfigFile() error = %v", err)
		}
		if cfg == nil || cfg.Days != nil || len(cfg.Modes) != 0 {
			t.Fatalf("loadConfigFile() = %+v, want empty config", cfg)
		}
	})

	t.Run("missing path returns empty config", func(t *testing.T) {
		cfg, err := loadConfigFile(filepath.Join(t.TempDir(), "absent.yml"))
		if err != nil {
			t.Fatalf("loadConfigFile() error = %v", err)
		}
		if cfg == nil || cfg.Keep != nil || len(cfg.Modes) != 0 {
			t.Fatalf("loadConfigFile() = %+v, want empty config", cfg)
		}
	})

	t.Run("unsupported extension errors", func(t *testing.T) {
		_, err := loadConfigFile(filepath.Join(t.TempDir(), "release-cleaner.json"))
		if err == nil || !strings.Contains(err.Error(), "只支持 .yml 或 .yaml") {
			t.Fatalf("loadConfigFile() error = %v, want unsupported extension error", err)
		}
	})

	t.Run("parses global and mode sections", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "release-cleaner.yml")
		content := `
keep: 5
days: 30
dry_run: true
modes:
  by_count:
    keep: 3
    delete_git_tag: false
  regex:
    regex: '^test-'
`
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		cfg, err := loadConfigFile(path)
		if err != nil {
			t.Fatalf("loadConfigFile() error = %v", err)
		}
		if cfg.keepString() != "5" || cfg.daysString() != "30" || cfg.dryRunString() != "true" {
			t.Fatalf("global = keep %q, days %q, dry_run %q; want 5, 30, true", cfg.keepString(), cfg.daysString(), cfg.dryRunString())
		}
		if got := cfg.Modes["by_count"].keepString(); got != "3" {
			t.Fatalf("by_count keep = %q, want 3", got)
		}
		if got := cfg.Modes["by_count"].deleteTagString(); got != "false" {
			t.Fatalf("by_count delete_git_tag = %q, want false", got)
		}
		if got := cfg.Modes["regex"].regexString(); got != "^test-" {
			t.Fatalf("regex regex = %q, want ^test-", got)
		}
	})

	t.Run("unknown field errors", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "release-cleaner.yml")
		if err := os.WriteFile(path, []byte("unknown_key: 1\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		_, err := loadConfigFile(path)
		if err == nil {
			t.Fatal("loadConfigFile() error = nil, want unknown field error")
		}
	})
}

// clearActionInputs 清空 Action 输入相关环境变量，模拟 CI 未直接配置这些参数。
func clearActionInputs(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"INPUT_MODE", "INPUT_KEEP", "INPUT_DAYS", "INPUT_REGEX",
		"INPUT_PROTECT", "INPUT_PREFIX", "INPUT_DELETE_GIT_TAG", "INPUT_DRY_RUN",
	} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
}

func TestReadSettingsResolvesFromConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-cleaner.yml")
	content := `
protect: '^keep-me$'
prefix: 'app-'
dry_run: false
modes:
  by_count:
    keep: 2
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Run("mode section beats global", func(t *testing.T) {
		clearActionInputs(t)
		t.Setenv("INPUT_CONFIG_FILE", path)
		t.Setenv("INPUT_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "acme/app")
		t.Setenv("INPUT_MODE", "by_count")

		s, err := readSettings()
		if err != nil {
			t.Fatalf("readSettings() error = %v", err)
		}
		if s.keep != 2 || s.sources["keep"] != "mode 配置" {
			t.Fatalf("keep = %d (%s), want 2 (mode 配置)", s.keep, s.sources["keep"])
		}
		if s.protectPattern != "^keep-me$" || s.sources["protect"] != "全局配置" {
			t.Fatalf("protect = %q (%s), want ^keep-me$ (全局配置)", s.protectPattern, s.sources["protect"])
		}
		if s.dryRun || s.sources["dry_run"] != "全局配置" {
			t.Fatalf("dry_run = %t (%s), want false (全局配置)", s.dryRun, s.sources["dry_run"])
		}
		if s.prefix != "app-" || s.sources["prefix"] != "全局配置" {
			t.Fatalf("prefix = %q (%s), want app- (全局配置)", s.prefix, s.sources["prefix"])
		}
	})

	t.Run("prefix in mode section errors", func(t *testing.T) {
		clearActionInputs(t)
		badPath := filepath.Join(t.TempDir(), "bad-prefix.yml")
		if err := os.WriteFile(badPath, []byte("modes:\n  by_count:\n    prefix: 'app-'\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		t.Setenv("INPUT_CONFIG_FILE", badPath)
		t.Setenv("INPUT_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "acme/app")
		t.Setenv("INPUT_MODE", "by_count")

		_, err := readSettings()
		if err == nil || !strings.Contains(err.Error(), "modes 下不支持 prefix") {
			t.Fatalf("readSettings() error = %v, want prefix in mode section error", err)
		}
	})

	t.Run("ci beats config file", func(t *testing.T) {
		clearActionInputs(t)
		t.Setenv("INPUT_CONFIG_FILE", path)
		t.Setenv("INPUT_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "acme/app")
		t.Setenv("INPUT_MODE", "by_count")
		t.Setenv("INPUT_KEEP", "1")

		s, err := readSettings()
		if err != nil {
			t.Fatalf("readSettings() error = %v", err)
		}
		if s.keep != 1 || s.sources["keep"] != "ci" {
			t.Fatalf("keep = %d (%s), want 1 (ci)", s.keep, s.sources["keep"])
		}
	})

	t.Run("missing default config file is ignored", func(t *testing.T) {
		clearActionInputs(t)
		t.Chdir(t.TempDir())
		t.Setenv("INPUT_CONFIG_FILE", "")
		t.Setenv("INPUT_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "acme/app")

		s, err := readSettings()
		if err != nil {
			t.Fatalf("readSettings() error = %v", err)
		}
		if s.configFile != defaultConfigPath || s.sources["config_file"] != "默认值" {
			t.Fatalf("config_file = %q (%s), want %q (默认值)", s.configFile, s.sources["config_file"], defaultConfigPath)
		}
	})

	t.Run("default yaml config file is read", func(t *testing.T) {
		clearActionInputs(t)
		dir := t.TempDir()
		t.Chdir(dir)
		if err := os.MkdirAll(filepath.Join(dir, ".github"), 0o750); err != nil {
			t.Fatalf("mkdir .github: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, defaultConfigPathAlt), []byte("keep: 7\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		t.Setenv("INPUT_CONFIG_FILE", "")
		t.Setenv("INPUT_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "acme/app")

		s, err := readSettings()
		if err != nil {
			t.Fatalf("readSettings() error = %v", err)
		}
		if s.configFile != defaultConfigPathAlt {
			t.Fatalf("config_file = %q, want %q", s.configFile, defaultConfigPathAlt)
		}
		if s.keep != 7 || s.sources["keep"] != "全局配置" {
			t.Fatalf("keep = %d (%s), want 7 (全局配置)", s.keep, s.sources["keep"])
		}
	})

	t.Run("unsupported config file extension errors", func(t *testing.T) {
		clearActionInputs(t)
		t.Setenv("INPUT_CONFIG_FILE", filepath.Join(t.TempDir(), "release-cleaner.json"))
		t.Setenv("INPUT_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "acme/app")

		_, err := readSettings()
		if err == nil || !strings.Contains(err.Error(), "只支持 .yml 或 .yaml") {
			t.Fatalf("readSettings() error = %v, want unsupported extension error", err)
		}
	})

	t.Run("unknown mode section errors", func(t *testing.T) {
		clearActionInputs(t)
		badPath := filepath.Join(t.TempDir(), "bad.yml")
		if err := os.WriteFile(badPath, []byte("modes:\n  typo_mode:\n    keep: 1\n"), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		t.Setenv("INPUT_CONFIG_FILE", badPath)
		t.Setenv("INPUT_TOKEN", "test-token")
		t.Setenv("GITHUB_REPOSITORY", "acme/app")

		_, err := readSettings()
		if err == nil || !strings.Contains(err.Error(), "typo_mode") {
			t.Fatalf("readSettings() error = %v, want unknown mode error", err)
		}
	})
}

func TestReadSettingsResolvesByCountDaysModeSection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "release-cleaner.yml")
	content := `
keep: 9
days: 60
modes:
  by_count_days:
    keep: 4
    days: 20
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	clearActionInputs(t)
	t.Setenv("INPUT_CONFIG_FILE", path)
	t.Setenv("INPUT_TOKEN", "test-token")
	t.Setenv("GITHUB_REPOSITORY", "acme/app")
	t.Setenv("INPUT_MODE", "by_count_days")

	s, err := readSettings()
	if err != nil {
		t.Fatalf("readSettings() error = %v", err)
	}
	if s.keep != 4 || s.sources["keep"] != "mode 配置" {
		t.Fatalf("keep = %d (%s), want 4 (mode 配置)", s.keep, s.sources["keep"])
	}
	if s.days != 20 || s.sources["days"] != "mode 配置" {
		t.Fatalf("days = %d (%s), want 20 (mode 配置)", s.days, s.sources["days"])
	}
}
