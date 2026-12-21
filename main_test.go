package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dtapps/release-cleaner-action/pkg/cleaner"
)

type runTestAPI struct {
	releases []cleaner.Release
	tags     []cleaner.Tag
	commits  map[string]string
	deleted  []string
}

func (api *runTestAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/releases":
		writeJSON(w, api.releases)
	case r.Method == http.MethodGet && r.URL.Path == "/repos/acme/app/tags":
		writeJSON(w, api.tags)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/acme/app/commits/"):
		sha := strings.TrimPrefix(r.URL.Path, "/repos/acme/app/commits/")
		writeJSON(w, map[string]any{"commit": map[string]any{"committer": map[string]any{"date": api.commits[sha]}}})
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/repos/acme/app/git/refs/tags/"):
		api.deleted = append(api.deleted, "tag:"+strings.TrimPrefix(r.URL.Path, "/repos/acme/app/git/refs/tags/"))
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/repos/acme/app/releases/"):
		api.deleted = append(api.deleted, "release:"+strings.TrimPrefix(r.URL.Path, "/repos/acme/app/releases/"))
	default:
		http.NotFound(w, r)
	}
}

func newRunTestServer(t *testing.T, api *runTestAPI) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return server
}

func assertDeleted(t *testing.T, got, want []string) {
	t.Helper()
	sorted := append([]string(nil), got...)
	sort.Strings(sorted)
	if !reflect.DeepEqual(sorted, want) {
		t.Fatalf("deleted = %v, want %v", sorted, want)
	}
}

func TestPrintSettings(t *testing.T) {
	s := settings{
		mode:           "by_count",
		keep:           5,
		days:           30,
		regexPattern:   "",
		protectPattern: `^(v\d+\.\d+\.\d+|latest|stable)$`,
		prefix:         "app-",
		deleteTag:      true,
		dryRun:         false,
		configFile:     ".github/release-cleaner.yml",
		apiEndpoint:    "https://api.github.com",
		token:          "secret-token",
		slug:           "acme/app",
		sources: map[string]string{
			"config_file":    "默认值",
			"mode":           "ci",
			"keep":           "mode 配置",
			"days":           "全局配置",
			"regex":          "默认值",
			"protect":        "默认值",
			"prefix":         "全局配置",
			"delete_git_tag": "ci",
			"dry_run":        "ci",
		},
	}
	var output bytes.Buffer
	printSettings(&output, s)
	for _, want := range []string{
		"输入参数:",
		"config_file=.github/release-cleaner.yml（配置文件，默认值）",
		"mode=by_count（清理模式，ci）",
		"keep=5（保留数量，mode 配置）",
		"days=30（保留天数，全局配置）",
		"prefix=app-（版本名称前缀，全局配置）",
		"delete_git_tag=true（是否清理 Git Tag，ci）",
		"dry_run=false（预演模式，ci）",
		"api_endpoint=https://api.github.com",
		"repository=acme/app",
		"token=******",
	} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("printSettings() 缺少 %q: %s", want, output.String())
		}
	}
	if strings.Contains(output.String(), "secret-token") {
		t.Error("printSettings() 泄漏了 token 明文")
	}
}

// TestRunCleansFromEnvironment 验证 Action 环境变量能正确传入 cleaner 并完成删除。
func TestRunCleansFromEnvironment(t *testing.T) {
	api := &runTestAPI{
		releases: []cleaner.Release{
			{ID: 1, TagName: "v1.0.0", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2.0.0", CreatedAt: "2024-02-01T00:00:00Z"},
			{ID: 3, TagName: "v3.0.0", CreatedAt: "2024-03-01T00:00:00Z"},
		},
		tags: []cleaner.Tag{
			{Name: "v1.0.0", Commit: cleaner.TagCommit{SHA: "sha1"}},
			{Name: "v2.0.0", Commit: cleaner.TagCommit{SHA: "sha2"}},
			{Name: "v3.0.0", Commit: cleaner.TagCommit{SHA: "sha3"}},
			{Name: "v4.0.0", Commit: cleaner.TagCommit{SHA: "sha4"}},
			{Name: "v5.0.0", Commit: cleaner.TagCommit{SHA: "sha5"}},
		},
		commits: map[string]string{
			"sha4": "2024-04-01T00:00:00Z",
			"sha5": "2024-05-01T00:00:00Z",
		},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "1", "^$", "true", "false")
	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}

	assertDeleted(t, api.deleted, []string{
		"release:1",
		"release:2",
		"tag:v1.0.0",
		"tag:v2.0.0",
		"tag:v3.0.0",
		"tag:v4.0.0",
	})
}

// TestRunByCountDaysFromEnvironment 验证 by_count_days 模式从环境变量到清理的完整链路。
func TestRunByCountDaysFromEnvironment(t *testing.T) {
	api := &runTestAPI{
		releases: []cleaner.Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2", CreatedAt: "2024-02-01T00:00:00Z"},
			{ID: 3, TagName: "v3", CreatedAt: "2024-03-01T00:00:00Z"},
		},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count_days", "1", "^$", "false", "false")
	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}

	assertDeleted(t, api.deleted, []string{"release:1", "release:2"})
}

// TestRunDryRunFromEnvironment 验证环境变量 dry_run 能阻止真实删除。
func TestRunDryRunFromEnvironment(t *testing.T) {
	api := &runTestAPI{
		releases: []cleaner.Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2", CreatedAt: "2024-02-01T00:00:00Z"},
		},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "1", "^$", "false", "true")
	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted = %v, want empty in dry-run", api.deleted)
	}
}

func TestRunWithPrefixSetting(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "5", "^$", "false", "true")
	t.Setenv("INPUT_PREFIX", "app-")

	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}
}

func TestRunInvalidProtectRegexFails(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", "(", "false", "false")
	err := run(io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "protect 正则非法") {
		t.Fatalf("run() error = %v, want invalid protect regex error", err)
	}
}

func TestReadSettingsValidationErrors(t *testing.T) {
	cases := []struct {
		name        string
		errContains string
		setup       func(t *testing.T)
	}{
		{
			name:        "missing token",
			errContains: "缺少必要参数 token",
			setup: func(t *testing.T) {
				if err := os.Unsetenv("INPUT_TOKEN"); err != nil {
					t.Fatalf("unset INPUT_TOKEN: %v", err)
				}
			},
		},
		{
			name:        "missing slug",
			errContains: "GITHUB_REPOSITORY",
			setup: func(t *testing.T) {
				if err := os.Unsetenv("GITHUB_REPOSITORY"); err != nil {
					t.Fatalf("unset GITHUB_REPOSITORY: %v", err)
				}
			},
		},
		{
			name:        "slug without slash",
			errContains: "owner/repo",
			setup:       func(t *testing.T) { t.Setenv("GITHUB_REPOSITORY", "acme") },
		},
		{
			name:        "nested slug",
			errContains: "owner/repo",
			setup:       func(t *testing.T) { t.Setenv("GITHUB_REPOSITORY", "acme/app/sub") },
		},
		{
			name:        "keep not a number",
			errContains: "参数 keep 必须是非负整数",
			setup:       func(t *testing.T) { t.Setenv("INPUT_KEEP", "abc") },
		},
		{
			name:        "keep negative",
			errContains: "参数 keep 必须是非负整数",
			setup:       func(t *testing.T) { t.Setenv("INPUT_KEEP", "-1") },
		},
		{
			name:        "days not a number",
			errContains: "参数 days 必须是非负整数",
			setup:       func(t *testing.T) { t.Setenv("INPUT_DAYS", "xyz") },
		},
		{
			name:        "unknown mode",
			errContains: "参数 mode 必须是 by_count / by_days / by_count_days / regex",
			setup:       func(t *testing.T) { t.Setenv("INPUT_MODE", "nope") },
		},
		{
			name:        "regex mode without regex",
			errContains: "必须提供 regex",
			setup:       func(t *testing.T) { t.Setenv("INPUT_MODE", "regex") },
		},
		{
			name:        "invalid delete_git_tag",
			errContains: "delete_git_tag 必须是布尔值",
			setup:       func(t *testing.T) { t.Setenv("INPUT_DELETE_GIT_TAG", "yes-please") },
		},
		{
			name:        "invalid dry_run",
			errContains: "dry_run 必须是布尔值",
			setup:       func(t *testing.T) { t.Setenv("INPUT_DRY_RUN", "maybe") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clearActionInputs(t)
			setEmptyConfigFile(t)
			t.Setenv("INPUT_TOKEN", "test-token")
			t.Setenv("GITHUB_REPOSITORY", "acme/app")
			tc.setup(t)

			_, err := readSettings()
			if err == nil || !strings.Contains(err.Error(), tc.errContains) {
				t.Fatalf("readSettings() error = %v, want error containing %q", err, tc.errContains)
			}
		})
	}
}

func TestReadSettingsAcceptsByCountDays(t *testing.T) {
	clearActionInputs(t)
	setEmptyConfigFile(t)
	t.Setenv("INPUT_TOKEN", "test-token")
	t.Setenv("GITHUB_REPOSITORY", "acme/app")
	t.Setenv("INPUT_MODE", "by_count_days")

	s, err := readSettings()
	if err != nil {
		t.Fatalf("readSettings() error = %v, want by_count_days accepted", err)
	}
	if s.mode != "by_count_days" {
		t.Fatalf("mode = %q, want by_count_days", s.mode)
	}
}

func TestSecretStatus(t *testing.T) {
	if got := secretStatus(""); got != "(未设置)" {
		t.Fatalf("secretStatus(\"\") = %q, want (未设置)", got)
	}
	if got := secretStatus("secret"); got != "******" {
		t.Fatalf("secretStatus(\"secret\") = %q, want ******", got)
	}
}

func TestParseBoolStringInvalid(t *testing.T) {
	_, err := parseBoolString("dry_run", "maybe")
	if err == nil || !strings.Contains(err.Error(), "dry_run 必须是布尔值") {
		t.Fatalf("parseBoolString() error = %v, want bool error", err)
	}
}

func TestLocalLocationUsesTimezoneOrFallsBackToUTC(t *testing.T) {
	t.Setenv("TZ", "Asia/Shanghai")
	if got := localLocation().String(); got != "Asia/Shanghai" {
		t.Fatalf("localLocation() = %q", got)
	}

	t.Setenv("TZ", "UTC")
	if got := localLocation(); got != time.UTC {
		t.Fatalf("localLocation() = %q, want UTC", got)
	}

	t.Setenv("TZ", "Invalid/Timezone")
	if got := localLocation(); got != time.UTC {
		t.Fatalf("localLocation() = %q, want UTC", got)
	}
}

func TestPrintTimeInfo(t *testing.T) {
	t.Setenv("TZ", "Asia/Shanghai")
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	before := time.Now().In(location).Add(-time.Second)
	var output bytes.Buffer
	printTimeInfo(&output)
	after := time.Now().In(location).Add(time.Second)

	const prefix = "当前时间: "
	const suffix = "，时区: Asia/Shanghai (+08:00)"
	line := strings.TrimSpace(output.String())
	if !strings.HasPrefix(line, prefix) || !strings.HasSuffix(line, suffix) {
		t.Fatalf("output = %q, want current time and Asia/Shanghai (+08:00)", output.String())
	}
	printed, err := time.ParseInLocation(time.DateTime, strings.TrimSuffix(strings.TrimPrefix(line, prefix), suffix), location)
	if err != nil {
		t.Fatalf("parse printed time %q: %v", line, err)
	}
	if printed.Before(before) || printed.After(after) {
		t.Fatalf("printed time = %s, want between %s and %s", printed, before, after)
	}
}

func setRunEnv(t *testing.T, apiURL, mode, keep, protect, deleteTag, dryRun string) {
	t.Helper()
	t.Setenv("GITHUB_API_URL", apiURL)
	t.Setenv("INPUT_TOKEN", "test-token")
	t.Setenv("GITHUB_REPOSITORY", "acme/app")
	t.Setenv("INPUT_MODE", mode)
	t.Setenv("INPUT_KEEP", keep)
	t.Setenv("INPUT_DAYS", "30")
	t.Setenv("INPUT_REGEX", "")
	t.Setenv("INPUT_PROTECT", protect)
	t.Setenv("INPUT_PREFIX", "")
	t.Setenv("INPUT_DELETE_GIT_TAG", deleteTag)
	t.Setenv("INPUT_DRY_RUN", dryRun)
	setEmptyConfigFile(t)
}

// setEmptyConfigFile 将配置文件指向临时空文件，隔离仓库内的示例配置。
func setEmptyConfigFile(t *testing.T) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release-cleaner.yml")
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatalf("write empty config file: %v", err)
	}
	t.Setenv("INPUT_CONFIG_FILE", path)
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
