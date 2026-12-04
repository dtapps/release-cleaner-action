package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/go-github/v93/github"
)

type runTestAPI struct {
	releases   []Release
	tags       []Tag
	commits    map[string]string
	fail       map[string]bool
	failOnce   map[string]bool
	deleted    []string
	tagDELETEs int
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
		api.tagDELETEs++
		api.delete(w, "tag:"+strings.TrimPrefix(r.URL.Path, "/repos/acme/app/git/refs/tags/"))
	case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/repos/acme/app/releases/"):
		api.delete(w, "release:"+strings.TrimPrefix(r.URL.Path, "/repos/acme/app/releases/"))
	default:
		http.NotFound(w, r)
	}
}

func (api *runTestAPI) delete(w http.ResponseWriter, key string) {
	api.deleted = append(api.deleted, key)
	if api.fail[key] {
		http.Error(w, "delete failed", http.StatusInternalServerError)
		return
	}
	if api.failOnce[key] {
		delete(api.failOnce, key)
		http.Error(w, "delete failed once", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func newRunTestServer(t *testing.T, api *runTestAPI) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return server
}

func disableTagDeleteRetryDelay(t *testing.T) {
	t.Helper()
	origDelay := tagDeleteRetryDelay
	tagDeleteRetryDelay = 0
	t.Cleanup(func() { tagDeleteRetryDelay = origDelay })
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

func TestRunCleansReleasesAndTagsIndependentlyWhenCountsDiffer(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{
			{ID: 1, TagName: "v1.0.0", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2.0.0", CreatedAt: "2024-02-01T00:00:00Z"},
			{ID: 3, TagName: "v3.0.0", CreatedAt: "2024-03-01T00:00:00Z"},
		},
		tags: []Tag{
			{Name: "v1.0.0", Commit: TagCommit{SHA: "sha1"}},
			{Name: "v2.0.0", Commit: TagCommit{SHA: "sha2"}},
			{Name: "v3.0.0", Commit: TagCommit{SHA: "sha3"}},
			{Name: "v4.0.0", Commit: TagCommit{SHA: "sha4"}},
			{Name: "v5.0.0", Commit: TagCommit{SHA: "sha5"}},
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

func TestRunCleansOrphanTagsWhenNoReleases(t *testing.T) {
	api := &runTestAPI{
		tags: []Tag{
			{Name: "v1.0.0", Commit: TagCommit{SHA: "sha1"}},
			{Name: "v2.0.0", Commit: TagCommit{SHA: "sha2"}},
			{Name: "v3.0.0", Commit: TagCommit{SHA: "sha3"}},
		},
		commits: map[string]string{
			"sha1": "2024-01-01T00:00:00Z",
			"sha2": "2024-02-01T00:00:00Z",
			"sha3": "2024-03-01T00:00:00Z",
		},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "1", "^$", "true", "false")
	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}

	assertDeleted(t, api.deleted, []string{
		"tag:v1.0.0",
		"tag:v2.0.0",
	})
}

func TestRunCleansReleasesWhenNoTags(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{
			{ID: 1, TagName: "v1.0.0", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2.0.0", CreatedAt: "2024-02-01T00:00:00Z"},
			{ID: 3, TagName: "v3.0.0", CreatedAt: "2024-03-01T00:00:00Z"},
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
	})
}

func TestRunSkipsTagWhenSameNameReleaseDeleteFails(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"}},
		tags:     []Tag{{Name: "v1", Commit: TagCommit{SHA: "sha1"}}},
		commits:  map[string]string{"sha1": "2024-01-01T00:00:00Z"},
		fail:     map[string]bool{"release:1": true},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", "^$", "true", "false")
	if err := run(io.Discard, io.Discard); err == nil {
		t.Fatal("run() error = nil, want deletion failure")
	}

	assertDeleted(t, api.deleted, []string{"release:1"})
	if api.tagDELETEs != 0 {
		t.Fatalf("tag DELETE requests = %d, want 0 (skipped)", api.tagDELETEs)
	}
}

func TestRunReleaseFailureDoesNotBlockUnrelatedTag(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"}},
		tags:     []Tag{{Name: "orphan", Commit: TagCommit{SHA: "sha1"}}},
		commits:  map[string]string{"sha1": "2023-01-01T00:00:00Z"},
		fail:     map[string]bool{"release:1": true},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", "^$", "true", "false")
	if err := run(io.Discard, io.Discard); err == nil {
		t.Fatal("run() error = nil, want deletion failure")
	}

	assertDeleted(t, api.deleted, []string{"release:1", "tag:orphan"})
}

func TestRunRetriesTagDeleteAfterReleaseDeleted(t *testing.T) {
	disableTagDeleteRetryDelay(t)

	api := &runTestAPI{
		releases: []Release{{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"}},
		tags:     []Tag{{Name: "v1", Commit: TagCommit{SHA: "sha1"}}},
		commits:  map[string]string{"sha1": "2024-01-01T00:00:00Z"},
		failOnce: map[string]bool{"tag:v1": true},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", "^$", "true", "false")
	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}

	assertDeleted(t, api.deleted, []string{"release:1", "tag:v1", "tag:v1"})
	if api.tagDELETEs != 2 {
		t.Fatalf("tag DELETE requests = %d, want 2 (initial + 1 retry)", api.tagDELETEs)
	}
}

func TestRunTagDeletionFailureIsReported(t *testing.T) {
	disableTagDeleteRetryDelay(t)

	api := &runTestAPI{
		releases: []Release{{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"}},
		tags:     []Tag{{Name: "v1", Commit: TagCommit{SHA: "sha1"}}},
		commits:  map[string]string{"sha1": "2024-01-01T00:00:00Z"},
		fail:     map[string]bool{"tag:v1": true},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", "^$", "true", "false")
	if err := run(io.Discard, io.Discard); err == nil {
		t.Fatal("run() error = nil, want deletion failure")
	}

	assertDeleted(t, api.deleted, []string{"release:1", "tag:v1", "tag:v1", "tag:v1"})
	if api.tagDELETEs != 1+tagDeleteRetries {
		t.Fatalf("tag DELETE requests = %d, want %d (1 initial + %d retries)", api.tagDELETEs, 1+tagDeleteRetries, tagDeleteRetries)
	}
}

func TestRunDoesNotRetryOrphanTagDelete(t *testing.T) {
	disableTagDeleteRetryDelay(t)

	api := &runTestAPI{
		tags:    []Tag{{Name: "orphan", Commit: TagCommit{SHA: "sha1"}}},
		commits: map[string]string{"sha1": "2023-01-01T00:00:00Z"},
		fail:    map[string]bool{"tag:orphan": true},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", "^$", "true", "false")
	if err := run(io.Discard, io.Discard); err == nil {
		t.Fatal("run() error = nil, want deletion failure")
	}

	assertDeleted(t, api.deleted, []string{"tag:orphan"})
	if api.tagDELETEs != 1 {
		t.Fatalf("tag DELETE requests = %d, want 1 (no retry for orphan tag)", api.tagDELETEs)
	}
}

func TestFilterReleasesByDaysAndRegex(t *testing.T) {
	protect := regexp.MustCompile(`^(v2|test-protected)$`)
	match := regexp.MustCompile(`^test-`)

	t.Run("by_days deletes unprotected releases older than cutoff", func(t *testing.T) {
		releases := []Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2", CreatedAt: "2020-01-01T00:00:00Z"},
			{ID: 3, TagName: "test-1", CreatedAt: "2024-03-01T00:00:00Z"},
		}
		got := filterReleases(releases, "by_days", 0, 30, time.UTC, protect, nil)
		var names []string
		for _, rel := range got {
			names = append(names, rel.TagName)
		}
		if !reflect.DeepEqual(names, []string{"test-1", "v1"}) {
			t.Fatalf("by_days toDelete = %v, want [test-1 v1]", names)
		}
	})

	t.Run("by_days skips unparseable dates", func(t *testing.T) {
		releases := []Release{{ID: 1, TagName: "bad", CreatedAt: "not-a-time"}}
		if got := filterReleases(releases, "by_days", 0, 30, time.UTC, nil, nil); len(got) != 0 {
			t.Fatalf("by_days toDelete = %v, want empty", got)
		}
	})

	t.Run("regex deletes matching unprotected releases", func(t *testing.T) {
		releases := []Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "test-1", CreatedAt: "2024-03-01T00:00:00Z"},
			{ID: 3, TagName: "test-protected", CreatedAt: "2024-04-01T00:00:00Z"},
		}
		got := filterReleases(releases, "regex", 0, 0, time.UTC, protect, match)
		var names []string
		for _, rel := range got {
			names = append(names, rel.TagName)
		}
		if !reflect.DeepEqual(names, []string{"test-1"}) {
			t.Fatalf("regex toDelete = %v, want [test-1]", names)
		}
	})
}

func TestFilterTagsByDaysAndRegex(t *testing.T) {
	protect := regexp.MustCompile(`^(v2|test-protected)$`)
	match := regexp.MustCompile(`^test-`)

	t.Run("by_days deletes unprotected tags older than cutoff", func(t *testing.T) {
		tags := []Tag{
			{Name: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{Name: "v2", CreatedAt: "2020-01-01T00:00:00Z"},
			{Name: "test-1", CreatedAt: "2024-03-01T00:00:00Z"},
		}
		got := filterTags(tags, "by_days", 0, 30, time.UTC, protect, nil)
		var names []string
		for _, tag := range got {
			names = append(names, tag.Name)
		}
		if !reflect.DeepEqual(names, []string{"test-1", "v1"}) {
			t.Fatalf("by_days toDelete = %v, want [test-1 v1]", names)
		}
	})

	t.Run("by_days skips unparseable dates", func(t *testing.T) {
		tags := []Tag{{Name: "bad", CreatedAt: "not-a-time"}}
		if got := filterTags(tags, "by_days", 0, 30, time.UTC, nil, nil); len(got) != 0 {
			t.Fatalf("by_days toDelete = %v, want empty", got)
		}
	})

	t.Run("regex deletes matching unprotected tags", func(t *testing.T) {
		tags := []Tag{
			{Name: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{Name: "test-1", CreatedAt: "2024-03-01T00:00:00Z"},
			{Name: "test-protected", CreatedAt: "2024-04-01T00:00:00Z"},
		}
		got := filterTags(tags, "regex", 0, 0, time.UTC, protect, match)
		var names []string
		for _, tag := range got {
			names = append(names, tag.Name)
		}
		if !reflect.DeepEqual(names, []string{"test-1"}) {
			t.Fatalf("regex toDelete = %v, want [test-1]", names)
		}
	})
}

func TestRunDryRunListsCandidatesWithoutDeleting(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{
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

func TestRunProtectedOnlyKeepsEverything(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"}},
	}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", `^v\d+$`, "false", "false")
	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted = %v, want empty when all protected", api.deleted)
	}
}

func TestRunWithoutTagsOnlyChecksReleases(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "by_count", "0", "^$", "false", "false")
	if err := run(io.Discard, io.Discard); err != nil {
		t.Fatalf("run() error = %v", err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted = %v, want empty", api.deleted)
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

func TestRunInvalidMatchRegexFails(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	setRunEnv(t, server.URL, "regex", "0", "^$", "false", "false")
	t.Setenv("INPUT_REGEX", "(")
	err := run(io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "regex 正则非法") {
		t.Fatalf("run() error = %v, want invalid regex error", err)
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
			errContains: "参数 mode 必须是 by_count / by_days / regex",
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

func TestFetchCommitCreatedAtPrefersCommitterDate(t *testing.T) {
	var response string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		commit := map[string]any{}
		switch response {
		case "committer":
			commit["committer"] = map[string]any{"date": "2024-01-01T00:00:00Z"}
			commit["author"] = map[string]any{"date": "2023-01-01T00:00:00Z"}
		case "author":
			commit["author"] = map[string]any{"date": "2023-01-01T00:00:00Z"}
		}
		writeJSON(w, map[string]any{"commit": commit})
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "test-token")

	response = "committer"
	got, err := fetchCommitCreatedAt(context.Background(), client, "acme", "app", "sha1")
	if err != nil || got != "2024-01-01T00:00:00Z" {
		t.Fatalf("fetchCommitCreatedAt() = %q, %v; want committer date", got, err)
	}

	response = "author"
	got, err = fetchCommitCreatedAt(context.Background(), client, "acme", "app", "sha1")
	if err != nil || got != "2023-01-01T00:00:00Z" {
		t.Fatalf("fetchCommitCreatedAt() = %q, %v; want author date fallback", got, err)
	}

	response = "none"
	if _, err = fetchCommitCreatedAt(context.Background(), client, "acme", "app", "sha1"); err == nil || !strings.Contains(err.Error(), "缺少时间信息") {
		t.Fatalf("fetchCommitCreatedAt() error = %v, want missing date error", err)
	}
}

func TestPopulateTagCreatedAtRequiresCommitSHA(t *testing.T) {
	client := newTestClient(t, "http://127.0.0.1:1", "test-token")
	tags := []Tag{{Name: "v1"}}
	err := populateTagCreatedAt(context.Background(), client, "acme", "app", tags, nil, time.UTC, nil)
	if err == nil || !strings.Contains(err.Error(), "缺少 commit SHA") {
		t.Fatalf("populateTagCreatedAt() error = %v, want missing commit SHA error", err)
	}
}

func TestFetchAllReleasesReturnsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "test-token")
	if _, err := fetchAllReleases(context.Background(), client, "acme", "app"); err == nil {
		t.Fatal("fetchAllReleases() error = nil, want API error")
	}
}

func TestFetchAllTagsReturnsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "test-token")
	if _, err := fetchAllTags(context.Background(), client, "acme", "app"); err == nil {
		t.Fatal("fetchAllTags() error = nil, want API error")
	}
}

func TestFetchAllTagsPaginationError(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page == 1 {
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/acme/app/tags?page=2>; rel="next"`, server.URL))
		} else {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		writeJSON(w, []Tag{{Name: "v1", Commit: TagCommit{SHA: "sha1"}}})
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "test-token")
	if _, err := fetchAllTags(context.Background(), client, "acme", "app"); err == nil {
		t.Fatal("fetchAllTags() error = nil, want pagination API error")
	}
}

func TestFetchCommitCreatedAtReturnsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "test-token")
	if _, err := fetchCommitCreatedAt(context.Background(), client, "acme", "app", "sha1"); err == nil {
		t.Fatal("fetchCommitCreatedAt() error = nil, want API error")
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

func TestFetchAllReleasesFollowsPaginationAndAuthenticates(t *testing.T) {
	var pages []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Accept"); got != "application/vnd.github.v3+json" {
			t.Errorf("Accept = %q", got)
		}
		if got := r.Header.Get("X-GitHub-Api-Version"); got == "" {
			t.Error("missing X-GitHub-Api-Version")
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		pages = append(pages, r.URL.Query().Get("page"))
		if page < 3 {
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/acme/app/releases?page=%d>; rel="next"`, server.URL, page+1))
		}
		writeJSON(w, []Release{{ID: int64(page), TagName: "v1.0.0", CreatedAt: "2024-01-01T00:00:00Z"}})
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "test-token")
	releases, err := fetchAllReleases(context.Background(), client, "acme", "app")
	if err != nil {
		t.Fatalf("fetchAllReleases() error = %v", err)
	}
	if len(releases) != 3 || releases[0].ID != 1 || releases[2].ID != 3 {
		t.Fatalf("releases = %+v", releases)
	}
	if !reflect.DeepEqual(pages, []string{"1", "2", "3"}) {
		t.Fatalf("pages = %v", pages)
	}
}

func TestDeleteGitTagPreservesSlashesInTagName(t *testing.T) {
	var deleted string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deleted = r.URL.EscapedPath()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL, "test-token")
	if err := deleteGitTag(context.Background(), client, "acme", "app", "release/v1.0.0"); err != nil {
		t.Fatalf("deleteGitTag() error = %v", err)
	}
	want := "/repos/acme/app/git/refs/tags/release/v1.0.0"
	if deleted != want {
		t.Fatalf("deleted path = %q, want %q", deleted, want)
	}
}

func newTestClient(t *testing.T, apiURL, token string) *github.Client {
	t.Helper()
	client, err := github.NewClient(github.WithAuthToken(token), github.WithURLs(&apiURL, nil))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	return client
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

func Example_filterTags() {
	tags := []Tag{
		{Name: "v1.0.0", CreatedAt: "2024-01-01T00:00:00Z"},
		{Name: "v2.0.0", CreatedAt: "2024-02-01T00:00:00Z"},
		{Name: "v3.0.0", CreatedAt: "2024-03-01T00:00:00Z"},
	}
	for _, tag := range filterTags(tags, "by_count", 1, 0, time.UTC, nil, nil) {
		fmt.Println(tag.Name)
	}
	// Output:
	// v2.0.0
	// v1.0.0
}
