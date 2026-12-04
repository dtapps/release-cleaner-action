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
