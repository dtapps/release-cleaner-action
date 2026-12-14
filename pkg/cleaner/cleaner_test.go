package cleaner

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// runOptions 构造测试用的清理参数，复用 acme/app 这个测试仓库。
func runOptions(t *testing.T, apiURL, mode string, keep int, protect string, deleteTag, dryRun bool) Options {
	t.Helper()
	return Options{
		Client:    newTestClient(t, apiURL),
		Owner:     "acme",
		Repo:      "app",
		Mode:      mode,
		Keep:      keep,
		Days:      30,
		Protect:   protect,
		DeleteTag: deleteTag,
		DryRun:    dryRun,
		Location:  time.UTC,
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

	result, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 1, "^$", true, false))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	assertDeleted(t, api.deleted, []string{
		"release:1",
		"release:2",
		"tag:v1.0.0",
		"tag:v2.0.0",
		"tag:v3.0.0",
		"tag:v4.0.0",
	})
	if len(result.PlannedReleases) != 2 || len(result.PlannedTags) != 4 {
		t.Fatalf("planned = %d releases, %d tags; want 2, 4", len(result.PlannedReleases), len(result.PlannedTags))
	}
	if result.ReleaseDeleted != 2 || result.TagDeleted != 4 {
		t.Fatalf("deleted counts = %d releases, %d tags; want 2, 4", result.ReleaseDeleted, result.TagDeleted)
	}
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

	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 1, "^$", true, false)); err != nil {
		t.Fatalf("Run() error = %v", err)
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

	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 1, "^$", true, false)); err != nil {
		t.Fatalf("Run() error = %v", err)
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

	result, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "^$", true, false))
	if err == nil {
		t.Fatal("Run() error = nil, want deletion failure")
	}

	assertDeleted(t, api.deleted, []string{"release:1"})
	if api.tagDELETEs != 0 {
		t.Fatalf("tag DELETE requests = %d, want 0 (skipped)", api.tagDELETEs)
	}
	if result.TagSkipped != 1 || result.ReleaseFailed != 1 {
		t.Fatalf("result = %+v, want 1 skipped tag and 1 failed release", result)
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

	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "^$", true, false)); err == nil {
		t.Fatal("Run() error = nil, want deletion failure")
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

	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "^$", true, false)); err != nil {
		t.Fatalf("Run() error = %v", err)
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

	result, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "^$", true, false))
	if err == nil {
		t.Fatal("Run() error = nil, want deletion failure")
	}

	assertDeleted(t, api.deleted, []string{"release:1", "tag:v1", "tag:v1", "tag:v1"})
	if api.tagDELETEs != 1+tagDeleteRetries {
		t.Fatalf("tag DELETE requests = %d, want %d (1 initial + %d retries)", api.tagDELETEs, 1+tagDeleteRetries, tagDeleteRetries)
	}
	if result.TagFailed != 1 {
		t.Fatalf("TagFailed = %d, want 1", result.TagFailed)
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

	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "^$", true, false)); err == nil {
		t.Fatal("Run() error = nil, want deletion failure")
	}

	assertDeleted(t, api.deleted, []string{"tag:orphan"})
	if api.tagDELETEs != 1 {
		t.Fatalf("tag DELETE requests = %d, want 1 (no retry for orphan tag)", api.tagDELETEs)
	}
}

func TestRunDryRunListsCandidatesWithoutDeleting(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2", CreatedAt: "2024-02-01T00:00:00Z"},
		},
	}
	server := newRunTestServer(t, api)

	result, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 1, "^$", false, true))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted = %v, want empty in dry-run", api.deleted)
	}
	if len(result.PlannedReleases) != 1 {
		t.Fatalf("PlannedReleases = %v, want 1 item", result.PlannedReleases)
	}
}

func TestRunProtectedOnlyKeepsEverything(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"}},
	}
	server := newRunTestServer(t, api)

	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, `^v\d+$`, false, false)); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted = %v, want empty when all protected", api.deleted)
	}
}

func TestRunWithoutTagsOnlyChecksReleases(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "^$", false, false)); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(api.deleted) != 0 {
		t.Fatalf("deleted = %v, want empty", api.deleted)
	}
}

func TestRunInvalidProtectRegexFails(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	_, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "(", false, false))
	if err == nil || !strings.Contains(err.Error(), "protect 正则非法") {
		t.Fatalf("Run() error = %v, want invalid protect regex error", err)
	}
}

func TestRunInvalidMatchRegexFails(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	opts := runOptions(t, server.URL, ModeRegex, 0, "^$", false, false)
	opts.Regex = "("
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "regex 正则非法") {
		t.Fatalf("Run() error = %v, want invalid regex error", err)
	}
}

func TestRunValidatesOptions(t *testing.T) {
	api := &runTestAPI{}
	server := newRunTestServer(t, api)

	cases := []struct {
		name        string
		opts        Options
		errContains string
	}{
		{
			name:        "missing client",
			opts:        Options{Owner: "acme", Repo: "app"},
			errContains: "client 不能为空",
		},
		{
			name:        "missing owner",
			opts:        Options{Client: newTestClient(t, server.URL), Repo: "app"},
			errContains: "owner 和 repo 不能为空",
		},
		{
			name:        "unknown mode",
			opts:        Options{Client: newTestClient(t, server.URL), Owner: "acme", Repo: "app", Mode: "nope"},
			errContains: "mode 必须是",
		},
		{
			name:        "regex mode without regex",
			opts:        Options{Client: newTestClient(t, server.URL), Owner: "acme", Repo: "app", Mode: ModeRegex},
			errContains: "必须提供 regex",
		},
		{
			name:        "negative keep",
			opts:        Options{Client: newTestClient(t, server.URL), Owner: "acme", Repo: "app", Keep: -1},
			errContains: "keep 必须是非负整数",
		},
		{
			name:        "negative days",
			opts:        Options{Client: newTestClient(t, server.URL), Owner: "acme", Repo: "app", Days: -1},
			errContains: "days 必须是非负整数",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Run(context.Background(), tc.opts); err == nil || !strings.Contains(err.Error(), tc.errContains) {
				t.Fatalf("Run() error = %v, want error containing %q", err, tc.errContains)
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

	client := newTestClient(t, server.URL)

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
	client := newTestClient(t, "http://127.0.0.1:1")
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

	client := newTestClient(t, server.URL)
	if _, err := fetchAllReleases(context.Background(), client, "acme", "app"); err == nil {
		t.Fatal("fetchAllReleases() error = nil, want API error")
	}
}

func TestFetchAllTagsReturnsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL)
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

	client := newTestClient(t, server.URL)
	if _, err := fetchAllTags(context.Background(), client, "acme", "app"); err == nil {
		t.Fatal("fetchAllTags() error = nil, want pagination API error")
	}
}

func TestFetchCommitCreatedAtReturnsAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	client := newTestClient(t, server.URL)
	if _, err := fetchCommitCreatedAt(context.Background(), client, "acme", "app", "sha1"); err == nil {
		t.Fatal("fetchCommitCreatedAt() error = nil, want API error")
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

	client := newTestClient(t, server.URL)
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

	client := newTestClient(t, server.URL)
	if err := deleteGitTag(context.Background(), client, "acme", "app", "release/v1.0.0"); err != nil {
		t.Fatalf("deleteGitTag() error = %v", err)
	}
	want := "/repos/acme/app/git/refs/tags/release/v1.0.0"
	if deleted != want {
		t.Fatalf("deleted path = %q, want %q", deleted, want)
	}
}

func TestRunPrefixFiltersCandidatesAndWrapsPatterns(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{
			{ID: 1, TagName: "app-v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "app-v2", CreatedAt: "2024-02-01T00:00:00Z"},
			{ID: 3, TagName: "app-v3", CreatedAt: "2024-03-01T00:00:00Z"},
			{ID: 4, TagName: "app-v4", CreatedAt: "2024-04-01T00:00:00Z"},
			{ID: 5, TagName: "app-stable", CreatedAt: "2024-05-01T00:00:00Z"},
		},
		tags: []Tag{
			{Name: "app-v4", Commit: TagCommit{SHA: "sha4"}},
			{Name: "no-prefix-orphan", Commit: TagCommit{SHA: ""}}, // 无前缀孤儿 Tag 缺少时间，应被过滤而非报错
			{Name: "app-v1", Commit: TagCommit{SHA: "sha1"}},
			{Name: "app-v2", Commit: TagCommit{SHA: "sha2"}},
			{Name: "app-v3", Commit: TagCommit{SHA: "sha3"}},
		},
	}
	server := newRunTestServer(t, api)
	opts := runOptions(t, server.URL, ModeByCount, 1, `^(v\d+\.\d+\.\d+|stable)$`, true, false)
	opts.Prefix = "app-"

	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	// no-prefix-orphan 无前缀被过滤；app-stable 命中自动套前缀的 protect；
	// 剩余 app-v1..app-v4，保留最近 1 个，删除更早的 3 个。
	assertDeleted(t, api.deleted, []string{
		"release:1", "release:2", "release:3",
		"tag:app-v1", "tag:app-v2", "tag:app-v3",
	})
}

func TestRunRegexWithPrefixMatchesStrippedName(t *testing.T) {
	api := &runTestAPI{tags: []Tag{
		{Name: "app-test-orphan"},
		{Name: "other-test"},
	}}
	server := newRunTestServer(t, api)
	opts := runOptions(t, server.URL, ModeRegex, 0, "", true, false)
	opts.Prefix = "app-"
	opts.Regex = `^test-`

	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	// other-test 无前缀被过滤；app-test-orphan 匹配去前缀后的 ^test-。
	assertDeleted(t, api.deleted, []string{"tag:app-test-orphan"})
}

func TestWrapPatternWithPrefix(t *testing.T) {
	if got := wrapPatternWithPrefix("app-", `^(v\d+|stable)$`); got != `^app-(?:(v\d+|stable)$)` {
		t.Fatalf("wrapPatternWithPrefix() = %q, want %q", got, `^app-(?:(v\d+|stable)$)`)
	}
	if got := wrapPatternWithPrefix("app-", "^test-"); got != `^app-(?:test-)` {
		t.Fatalf("wrapPatternWithPrefix() = %q, want %q", got, `^app-(?:test-)`)
	}
}

func TestRunSkipsPrefixedVersionsWithoutPrefix(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2", CreatedAt: "2024-02-01T00:00:00Z"},
			{ID: 3, TagName: "lib-v1.0.0", CreatedAt: "2024-03-01T00:00:00Z"},
			{ID: 4, TagName: "lib-v2.0.0", CreatedAt: "2024-04-01T00:00:00Z"},
			{ID: 5, TagName: "latest", CreatedAt: "2024-05-01T00:00:00Z"},
		},
		tags: []Tag{
			{Name: "lib-v1.0.0-orphan"}, // 带前缀孤儿 Tag 缺时间，应被跳过而非报错
			{Name: "v3", Commit: TagCommit{SHA: "sha3"}},
		},
		commits: map[string]string{"sha3": "2024-03-01T00:00:00Z"},
	}
	server := newRunTestServer(t, api)

	// keep 0：只有裸版本参与清理，lib-* 全部保留。
	if _, err := Run(context.Background(), runOptions(t, server.URL, ModeByCount, 0, "", true, false)); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertDeleted(t, api.deleted, []string{"release:1", "release:2", "release:5", "tag:v3"})
}

func TestPrefixedVersionPattern(t *testing.T) {
	matched := []string{"lib-v1.0.0", "cli-v2.0.0-beta.1", "my-lib-v1.2.3", "lib-v1.0"}
	unmatched := []string{"v1.0.0", "latest", "stable", "v1.0.0-nightly.20260101", "lib-orphan"}
	for _, name := range matched {
		if !prefixedVersionPattern.MatchString(name) {
			t.Errorf("prefixedVersionPattern.MatchString(%q) = false, want true", name)
		}
	}
	for _, name := range unmatched {
		if prefixedVersionPattern.MatchString(name) {
			t.Errorf("prefixedVersionPattern.MatchString(%q) = true, want false", name)
		}
	}
}

func TestRunRegexWithoutPrefixStillMatchesPrefixedName(t *testing.T) {
	api := &runTestAPI{releases: []Release{
		{ID: 1, TagName: "lib-test-1", CreatedAt: "2024-01-01T00:00:00Z"},
	}}
	server := newRunTestServer(t, api)
	opts := runOptions(t, server.URL, ModeRegex, 0, "", false, false)
	opts.Regex = `^lib-`

	// regex 模式按用户正则显式匹配，不做带前缀版本自动跳过。
	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertDeleted(t, api.deleted, []string{"release:1"})
}

func TestRunPrefixLogMentionsFilter(t *testing.T) {
	api := &runTestAPI{releases: []Release{
		{ID: 1, TagName: "app-v1", CreatedAt: "2024-01-01T00:00:00Z"},
		{ID: 2, TagName: "other", CreatedAt: "2024-02-01T00:00:00Z"},
	}}
	server := newRunTestServer(t, api)
	var output strings.Builder
	opts := runOptions(t, server.URL, ModeByCount, 0, `^$`, false, true)
	opts.Prefix = "app-"
	opts.Output = &output

	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, want := range []string{"按前缀 app- 过滤后共发现 1 个 Release", "计划删除 1 个 Release", "[1] app-v1"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("Run() output missing %q: %s", want, output.String())
		}
	}
}

func TestRunSkipsPrefixedLogCount(t *testing.T) {
	api := &runTestAPI{
		releases: []Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "lib-v1.0.0", CreatedAt: "2024-02-01T00:00:00Z"},
		},
		tags: []Tag{
			{Name: "v1", Commit: TagCommit{SHA: "sha1"}},
			{Name: "lib-v2.0.0", Commit: TagCommit{SHA: "sha2"}},
		},
		commits: map[string]string{"sha1": "2024-01-01T00:00:00Z", "sha2": "2024-02-01T00:00:00Z"},
	}
	server := newRunTestServer(t, api)
	var output strings.Builder
	opts := runOptions(t, server.URL, ModeByCount, 5, `^$`, true, true)
	opts.Output = &output

	if _, err := Run(context.Background(), opts); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, want := range []string{
		"跳过 1 个带名称前缀的 Release（未设置 prefix）",
		"跳过 1 个带名称前缀的 Git Tag（未设置 prefix）",
		"共发现 1 个 Release",
		"共发现 1 个 Git Tag",
	} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("Run() output missing %q: %s", want, output.String())
		}
	}
}

func newTestClient(t *testing.T, apiURL string) *github.Client {
	t.Helper()
	client, err := github.NewClient(github.WithAuthToken("test-token"), github.WithURLs(&apiURL, nil))
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	return client
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}
