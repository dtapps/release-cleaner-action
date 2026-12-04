// Package cleaner 提供清理 GitHub Release 与 Git Tag 的核心逻辑。
//
// 该包不读取 GitHub Actions 环境变量，也不加载配置文件：仓库、清理参数和
// 已初始化的 GitHub 客户端都由调用方通过 Options 传入，因此可以直接被其他
// Go 程序引用。
package cleaner

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"
)

// 清理模式，与 Action 的 mode 参数取值保持一致。
const (
	ModeByCount = "by_count"
	ModeByDays  = "by_days"
	ModeRegex   = "regex"
)

// 同名 Release 刚删除成功时，删除 Tag 若失败按此策略重试，规避 API 瞬时错误或最终一致性延迟。
var (
	tagDeleteRetries    = 2
	tagDeleteRetryDelay = 3 * time.Second
)

// Options 汇总一次清理任务所需的全部参数。
type Options struct {
	Client    *github.Client // 已初始化的 GitHub 客户端，必填
	Owner     string         // 仓库所有者，必填
	Repo      string         // 仓库名称，必填
	Mode      string         // 清理模式，留空时按 ModeByCount 处理
	Keep      int            // by_count 模式下保留最近多少个版本
	Days      int            // by_days 模式下保留多少天内的版本
	Regex     string         // regex 模式下匹配要删除的版本名
	Protect   string         // 保护名单正则，匹配的版本不会被删除；留空表示不保护
	DeleteTag bool           // 是否按相同规则独立清理 Git Tag
	DryRun    bool           // 预演模式，只列出候选版本而不执行删除
	Location  *time.Location // 时区，nil 时使用 time.Local，仍为空时回退 UTC
	Output    io.Writer      // 运行日志输出，nil 时丢弃
}

// Result 汇总一次清理的候选版本与执行结果。
type Result struct {
	PlannedReleases []Release // 计划删除的 Release
	PlannedTags     []Tag     // 计划删除的 Git Tag
	ReleaseDeleted  int       // Release 删除成功数
	ReleaseFailed   int       // Release 删除失败数
	TagDeleted      int       // Git Tag 删除成功数
	TagFailed       int       // Git Tag 删除失败数
	TagSkipped      int       // 因同名 Release 删除失败而跳过的 Git Tag 数
}

// Run 按 Options 获取 Release（以及可选的 Git Tag），筛选后执行清理。
// 预演模式下只输出候选清单；任何删除失败都会在 Result 中计数并返回汇总错误。
func Run(ctx context.Context, opts Options) (Result, error) {
	var result Result

	if opts.Client == nil {
		return result, fmt.Errorf("client 不能为空")
	}
	if opts.Owner == "" || opts.Repo == "" {
		return result, fmt.Errorf("owner 和 repo 不能为空")
	}

	mode := opts.Mode
	if mode == "" {
		mode = ModeByCount
	}
	switch mode {
	case ModeByCount, ModeByDays, ModeRegex:
	default:
		return result, fmt.Errorf("mode 必须是 %s / %s / %s，当前值: %q", ModeByCount, ModeByDays, ModeRegex, mode)
	}
	if mode == ModeRegex && opts.Regex == "" {
		return result, fmt.Errorf("mode=regex 时必须提供 regex")
	}
	if opts.Keep < 0 {
		return result, fmt.Errorf("keep 必须是非负整数，当前值: %d", opts.Keep)
	}
	if opts.Days < 0 {
		return result, fmt.Errorf("days 必须是非负整数，当前值: %d", opts.Days)
	}

	location := opts.Location
	if location == nil {
		location = time.Local
	}
	if location == nil {
		location = time.UTC
	}
	out := opts.Output
	if out == nil {
		out = io.Discard
	}

	var protectRegex *regexp.Regexp
	if opts.Protect != "" {
		var err error
		protectRegex, err = regexp.Compile(opts.Protect)
		if err != nil {
			return result, fmt.Errorf("参数 protect 正则非法: %w", err)
		}
	}
	var matchRegex *regexp.Regexp
	if opts.Regex != "" {
		var err error
		matchRegex, err = regexp.Compile(opts.Regex)
		if err != nil {
			return result, fmt.Errorf("参数 regex 正则非法: %w", err)
		}
	}

	releases, err := fetchAllReleases(ctx, opts.Client, opts.Owner, opts.Repo)
	if err != nil {
		return result, fmt.Errorf("获取 Release 列表失败: %w", err)
	}
	_, _ = fmt.Fprintf(out, "共发现 %d 个 Release\n", len(releases))

	var tags []Tag
	if opts.DeleteTag {
		tags, err = fetchAllTags(ctx, opts.Client, opts.Owner, opts.Repo)
		if err != nil {
			return result, fmt.Errorf("获取 Git Tag 列表失败: %w", err)
		}
		_, _ = fmt.Fprintf(out, "共发现 %d 个 Git Tag\n", len(tags))
		if mode != ModeRegex {
			if err := populateTagCreatedAt(ctx, opts.Client, opts.Owner, opts.Repo, tags, releases, location, protectRegex); err != nil {
				return result, fmt.Errorf("获取 Git Tag 时间失败: %w", err)
			}
		}
	}

	toDeleteReleases := filterReleases(releases, mode, opts.Keep, opts.Days, location, protectRegex, matchRegex)
	var toDeleteTags []Tag
	if opts.DeleteTag {
		toDeleteTags = filterTags(tags, mode, opts.Keep, opts.Days, location, protectRegex, matchRegex)
	}
	result.PlannedReleases = toDeleteReleases
	result.PlannedTags = toDeleteTags

	if len(toDeleteReleases) == 0 && len(toDeleteTags) == 0 {
		if !opts.DeleteTag {
			if len(releases) == 0 {
				_, _ = fmt.Fprintln(out, "没有需要清理的 Release")
			} else {
				_, _ = fmt.Fprintln(out, "所有版本都在保护范围内，无需清理")
			}
			return result, nil
		}
		if len(releases) == 0 && len(tags) == 0 {
			_, _ = fmt.Fprintln(out, "没有需要清理的 Release 或 Git Tag")
		} else {
			_, _ = fmt.Fprintln(out, "所有版本都在保护范围内或无需清理")
		}
		return result, nil
	}

	if len(toDeleteReleases) > 0 {
		_, _ = fmt.Fprintf(out, "\n计划删除 %d 个 Release:\n", len(toDeleteReleases))
		for _, rel := range toDeleteReleases {
			_, _ = fmt.Fprintf(out, "  [%d] %s (%s)\n", rel.ID, rel.TagName, displayTime(rel.CreatedAt, location))
		}
	}
	if len(toDeleteTags) > 0 {
		_, _ = fmt.Fprintf(out, "\n计划删除 %d 个 Git Tag:\n", len(toDeleteTags))
		for _, tag := range toDeleteTags {
			_, _ = fmt.Fprintf(out, "  %s (%s)\n", tag.Name, displayTime(tag.CreatedAt, location))
		}
	}

	if opts.DryRun {
		_, _ = fmt.Fprintln(out, "\ndry-run 模式，未执行任何删除。设置 dry_run: false 后生效")
		return result, nil
	}

	var deleteErrs []string
	failedReleaseTags := make(map[string]bool)
	deletedReleaseTags := make(map[string]bool)
	for _, rel := range toDeleteReleases {
		_, _ = fmt.Fprintf(out, "\n删除 Release [%d] %s... ", rel.ID, rel.TagName)
		if err := deleteRelease(ctx, opts.Client, opts.Owner, opts.Repo, rel.ID); err != nil {
			_, _ = fmt.Fprintf(out, "失败: %v\n", err)
			result.ReleaseFailed++
			failedReleaseTags[rel.TagName] = true
			deleteErrs = append(deleteErrs, fmt.Sprintf("Release %s: %v", rel.TagName, err))
			continue
		}
		_, _ = fmt.Fprintln(out, "Release 已删除")
		result.ReleaseDeleted++
		deletedReleaseTags[rel.TagName] = true
	}

	for _, tag := range toDeleteTags {
		if failedReleaseTags[tag.Name] {
			result.TagSkipped++
			_, _ = fmt.Fprintf(out, "\n跳过 Git Tag %s：同名 Release 删除失败，保持版本一致性\n", tag.Name)
			continue
		}
		_, _ = fmt.Fprintf(out, "\n删除 Git Tag %s... ", tag.Name)
		var err error
		if deletedReleaseTags[tag.Name] {
			err = deleteTagWithRetry(out, ctx, opts.Client, opts.Owner, opts.Repo, tag.Name, tagDeleteRetries, tagDeleteRetryDelay)
		} else {
			err = deleteGitTag(ctx, opts.Client, opts.Owner, opts.Repo, tag.Name)
		}
		if err != nil {
			_, _ = fmt.Fprintf(out, "失败: %v\n", err)
			result.TagFailed++
			deleteErrs = append(deleteErrs, fmt.Sprintf("Git Tag %s: %v", tag.Name, err))
			continue
		}
		_, _ = fmt.Fprintln(out, "Git Tag 已删除")
		result.TagDeleted++
	}

	_, _ = fmt.Fprintf(out, "\n完成: Release 成功 %d, 失败 %d; Git Tag 成功 %d, 失败 %d, 跳过 %d\n",
		result.ReleaseDeleted, result.ReleaseFailed, result.TagDeleted, result.TagFailed, result.TagSkipped)
	if len(deleteErrs) > 0 {
		return result, fmt.Errorf("删除失败 %d 项:\n  - %s", len(deleteErrs), strings.Join(deleteErrs, "\n  - "))
	}
	return result, nil
}

// fetchAllReleases 分页获取仓库的全部 Release。
func fetchAllReleases(ctx context.Context, client *github.Client, owner, repo string) ([]Release, error) {
	var all []Release
	opts := &github.ListOptions{Page: 1, PerPage: 100}
	for {
		pageReleases, resp, err := client.Repositories.ListReleases(ctx, owner, repo, opts)
		if err != nil {
			return nil, err
		}
		for _, rel := range pageReleases {
			all = append(all, Release{
				ID:        rel.GetID(),
				TagName:   rel.GetTagName(),
				CreatedAt: rel.GetCreatedAt().Format(time.RFC3339),
			})
		}
		if resp.NextPage == 0 {
			return all, nil
		}
		opts.Page = resp.NextPage
	}
}

// fetchAllTags 分页获取仓库的全部 Git Tag。
func fetchAllTags(ctx context.Context, client *github.Client, owner, repo string) ([]Tag, error) {
	var all []Tag
	opts := &github.ListOptions{Page: 1, PerPage: 100}
	for {
		pageTags, resp, err := client.Repositories.ListTags(ctx, owner, repo, opts)
		if err != nil {
			return nil, err
		}
		for _, tag := range pageTags {
			all = append(all, Tag{
				Name:   tag.GetName(),
				Commit: TagCommit{SHA: tag.GetCommit().GetSHA()},
			})
		}
		if resp.NextPage == 0 {
			return all, nil
		}
		opts.Page = resp.NextPage
	}
}

// populateTagCreatedAt 补充 Tag 时间，优先复用 Release 时间，否则查询提交时间。
func populateTagCreatedAt(ctx context.Context, client *github.Client, owner, repo string, tags []Tag, releases []Release, location *time.Location, protect *regexp.Regexp) error {
	releaseDates := make(map[string]string, len(releases))
	for _, rel := range releases {
		if rel.TagName != "" {
			releaseDates[rel.TagName] = rel.CreatedAt
		}
	}

	commitDates := make(map[string]string)
	for i := range tags {
		tag := &tags[i]
		if protect != nil && protect.MatchString(tag.Name) {
			continue
		}
		if createdAt, ok := releaseDates[tag.Name]; ok {
			if _, ok := parseCreatedAt(createdAt, location); ok {
				tag.CreatedAt = createdAt
				continue
			}
		}
		if tag.Commit.SHA == "" {
			return fmt.Errorf("Git Tag %s 缺少 commit SHA", tag.Name)
		}
		createdAt, ok := commitDates[tag.Commit.SHA]
		if !ok {
			var err error
			createdAt, err = fetchCommitCreatedAt(ctx, client, owner, repo, tag.Commit.SHA)
			if err != nil {
				return fmt.Errorf("Git Tag %s: %w", tag.Name, err)
			}
			commitDates[tag.Commit.SHA] = createdAt
		}
		tag.CreatedAt = createdAt
	}
	return nil
}

// fetchCommitCreatedAt 获取提交时间，优先使用 committer 时间。
func fetchCommitCreatedAt(ctx context.Context, client *github.Client, owner, repo, sha string) (string, error) {
	commit, _, err := client.Repositories.GetCommit(ctx, owner, repo, sha, nil)
	if err != nil {
		return "", err
	}
	if date := commit.GetCommit().GetCommitter().GetDate(); !date.IsZero() {
		return date.Format(time.RFC3339), nil
	}
	if date := commit.GetCommit().GetAuthor().GetDate(); !date.IsZero() {
		return date.Format(time.RFC3339), nil
	}
	return "", fmt.Errorf("提交 %s 缺少时间信息", sha)
}

// deleteRelease 删除指定 ID 的 Release。
func deleteRelease(ctx context.Context, client *github.Client, owner, repo string, id int64) error {
	_, err := client.Repositories.DeleteRelease(ctx, owner, repo, id)
	return err
}

// deleteGitTag 删除指定名称的 Git Tag 引用。
func deleteGitTag(ctx context.Context, client *github.Client, owner, repo, tag string) error {
	_, err := client.Git.DeleteRef(ctx, owner, repo, "tags/"+tag)
	return err
}

// deleteTagWithRetry 删除 Git Tag，失败时按固定间隔重试。
func deleteTagWithRetry(stdout io.Writer, ctx context.Context, client *github.Client, owner, repo, tag string, retries int, delay time.Duration) error {
	err := deleteGitTag(ctx, client, owner, repo, tag)
	for i := 0; err != nil && i < retries; i++ {
		time.Sleep(delay)
		_, _ = fmt.Fprintf(stdout, "重试 (%d/%d)... ", i+1, retries)
		err = deleteGitTag(ctx, client, owner, repo, tag)
	}
	return err
}
