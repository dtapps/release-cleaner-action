package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/go-github/v93/github"
)

// 同名 Release 刚删除成功时，删除 Tag 若失败按此策略重试，规避 API 瞬时错误或最终一致性延迟。
var (
	tagDeleteRetries    = 2
	tagDeleteRetryDelay = 3 * time.Second
)

type Release struct {
	ID        int64  `json:"id"`
	TagName   string `json:"tag_name"`
	CreatedAt string `json:"created_at"`
}

type Tag struct {
	Name      string    `json:"name"`
	Commit    TagCommit `json:"commit"`
	CreatedAt string    `json:"-"`
}

type TagCommit struct {
	SHA string `json:"sha"`
}

// settings 汇总一次运行解析后的全部入参。
type settings struct {
	mode           string
	keep           int
	days           int
	regexPattern   string
	protectPattern string
	deleteTag      bool
	dryRun         bool
	configFile     string
	apiEndpoint    string
	token          string
	slug           string
	sources        map[string]string
}

// main 启动清理任务，并在失败时输出错误并退出。
func main() {
	printTimeInfo(os.Stdout)
	if err := run(os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}
}

// readSettings 读取 Action 入参与配置文件，按 with 参数 > mode 配置 > 全局配置 > 默认值 的优先级合并并校验。
func readSettings() (settings, error) {
	s := settings{sources: map[string]string{}}
	var errs []string

	s.apiEndpoint = strings.TrimRight(getEnv("GITHUB_API_URL", "https://api.github.com"), "/")
	s.token = getEnv("INPUT_TOKEN", os.Getenv("GITHUB_TOKEN"))
	s.slug = os.Getenv("GITHUB_REPOSITORY")

	s.configFile = getEnv("INPUT_CONFIG_FILE", defaultConfigPath)
	if _, ok := lookupEnvNonEmpty("INPUT_CONFIG_FILE"); ok {
		s.sources["config_file"] = "ci"
	} else {
		s.sources["config_file"] = "默认值"
	}
	cfgFile, err := loadConfigFile(s.configFile, s.sources["config_file"] == "ci")
	if err != nil {
		return settings{}, err
	}

	s.mode = getEnv("INPUT_MODE", "by_count")
	if _, ok := lookupEnvNonEmpty("INPUT_MODE"); ok {
		s.sources["mode"] = "ci"
	} else {
		s.sources["mode"] = "默认值"
	}
	for name := range cfgFile.Modes {
		switch name {
		case "by_count", "by_days", "regex":
		default:
			errs = append(errs, fmt.Sprintf("配置文件 modes 包含未知模式 %q（仅支持 by_count / by_days / regex）", name))
		}
	}
	modeSection := cfgFile.Modes[s.mode]

	var keepValue, daysValue, deleteTagValue, dryRunValue string
	keepValue, s.sources["keep"] = resolveParam("INPUT_KEEP", "5", modeSection.keepString(), cfgFile.keepString())
	daysValue, s.sources["days"] = resolveParam("INPUT_DAYS", "30", modeSection.daysString(), cfgFile.daysString())
	s.regexPattern, s.sources["regex"] = resolveParam("INPUT_REGEX", "", modeSection.regexString(), cfgFile.regexString())
	s.protectPattern, s.sources["protect"] = resolveParam("INPUT_PROTECT", `^(v\d+\.\d+\.\d+|latest|stable)$`, modeSection.protectString(), cfgFile.protectString())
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
	case "by_count", "by_days", "regex":
	default:
		errs = append(errs, fmt.Sprintf("参数 mode 必须是 by_count / by_days / regex，当前值: %q", s.mode))
	}
	if s.mode == "regex" && s.regexPattern == "" {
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

// run 校验参数，筛选并清理 Release 与可选的 Git Tag。
func run(stdout, stderr io.Writer) error {
	s, err := readSettings()
	if err != nil {
		return err
	}
	printSettings(stderr, s)

	protectRegex, err := regexp.Compile(s.protectPattern)
	if err != nil {
		return fmt.Errorf("参数 protect 正则非法: %w", err)
	}
	var matchRegex *regexp.Regexp
	if s.regexPattern != "" {
		matchRegex, err = regexp.Compile(s.regexPattern)
		if err != nil {
			return fmt.Errorf("参数 regex 正则非法: %w", err)
		}
	}

	location := localLocation()
	_, _ = fmt.Fprintf(stdout, "使用时区: %s\n", location)

	ctx := context.Background()
	client, err := github.NewClient(
		github.WithTimeout(60*time.Second),
		github.WithAuthToken(s.token),
		github.WithURLs(&s.apiEndpoint, nil),
	)
	if err != nil {
		return fmt.Errorf("初始化 GitHub 客户端失败: %w", err)
	}

	owner, repo, _ := strings.Cut(s.slug, "/")
	releases, err := fetchAllReleases(ctx, client, owner, repo)
	if err != nil {
		return fmt.Errorf("获取 Release 列表失败: %w", err)
	}
	_, _ = fmt.Fprintf(stdout, "共发现 %d 个 Release\n", len(releases))

	var tags []Tag
	if s.deleteTag {
		tags, err = fetchAllTags(ctx, client, owner, repo)
		if err != nil {
			return fmt.Errorf("获取 Git Tag 列表失败: %w", err)
		}
		_, _ = fmt.Fprintf(stdout, "共发现 %d 个 Git Tag\n", len(tags))
		if s.mode != "regex" {
			if err := populateTagCreatedAt(ctx, client, owner, repo, tags, releases, location, protectRegex); err != nil {
				return fmt.Errorf("获取 Git Tag 时间失败: %w", err)
			}
		}
	}

	toDeleteReleases := filterReleases(releases, s.mode, s.keep, s.days, location, protectRegex, matchRegex)
	var toDeleteTags []Tag
	if s.deleteTag {
		toDeleteTags = filterTags(tags, s.mode, s.keep, s.days, location, protectRegex, matchRegex)
	}

	if len(toDeleteReleases) == 0 && len(toDeleteTags) == 0 {
		if !s.deleteTag {
			if len(releases) == 0 {
				_, _ = fmt.Fprintln(stdout, "没有需要清理的 Release")
			} else {
				_, _ = fmt.Fprintln(stdout, "所有版本都在保护范围内，无需清理")
			}
			return nil
		}
		if len(releases) == 0 && len(tags) == 0 {
			_, _ = fmt.Fprintln(stdout, "没有需要清理的 Release 或 Git Tag")
		} else {
			_, _ = fmt.Fprintln(stdout, "所有版本都在保护范围内或无需清理")
		}
		return nil
	}

	if len(toDeleteReleases) > 0 {
		_, _ = fmt.Fprintf(stdout, "\n计划删除 %d 个 Release:\n", len(toDeleteReleases))
		for _, rel := range toDeleteReleases {
			_, _ = fmt.Fprintf(stdout, "  [%d] %s (%s)\n", rel.ID, rel.TagName, displayTime(rel.CreatedAt, location))
		}
	}
	if len(toDeleteTags) > 0 {
		_, _ = fmt.Fprintf(stdout, "\n计划删除 %d 个 Git Tag:\n", len(toDeleteTags))
		for _, tag := range toDeleteTags {
			_, _ = fmt.Fprintf(stdout, "  %s (%s)\n", tag.Name, displayTime(tag.CreatedAt, location))
		}
	}

	if s.dryRun {
		_, _ = fmt.Fprintln(stdout, "\ndry-run 模式，未执行任何删除。设置 dry_run: false 后生效")
		return nil
	}

	var deleteErrs []string
	releaseSuccess, releaseFail := 0, 0
	failedReleaseTags := make(map[string]bool)
	deletedReleaseTags := make(map[string]bool)
	for _, rel := range toDeleteReleases {
		_, _ = fmt.Fprintf(stdout, "\n删除 Release [%d] %s... ", rel.ID, rel.TagName)
		if err := deleteRelease(ctx, client, owner, repo, rel.ID); err != nil {
			_, _ = fmt.Fprintf(stdout, "失败: %v\n", err)
			releaseFail++
			failedReleaseTags[rel.TagName] = true
			deleteErrs = append(deleteErrs, fmt.Sprintf("Release %s: %v", rel.TagName, err))
			continue
		}
		_, _ = fmt.Fprintln(stdout, "Release 已删除")
		releaseSuccess++
		deletedReleaseTags[rel.TagName] = true
	}

	tagSuccess, tagFail, tagSkipped := 0, 0, 0
	for _, tag := range toDeleteTags {
		if failedReleaseTags[tag.Name] {
			tagSkipped++
			_, _ = fmt.Fprintf(stdout, "\n跳过 Git Tag %s：同名 Release 删除失败，保持版本一致性\n", tag.Name)
			continue
		}
		_, _ = fmt.Fprintf(stdout, "\n删除 Git Tag %s... ", tag.Name)
		var err error
		if deletedReleaseTags[tag.Name] {
			err = deleteTagWithRetry(stdout, ctx, client, owner, repo, tag.Name, tagDeleteRetries, tagDeleteRetryDelay)
		} else {
			err = deleteGitTag(ctx, client, owner, repo, tag.Name)
		}
		if err != nil {
			_, _ = fmt.Fprintf(stdout, "失败: %v\n", err)
			tagFail++
			deleteErrs = append(deleteErrs, fmt.Sprintf("Git Tag %s: %v", tag.Name, err))
			continue
		}
		_, _ = fmt.Fprintln(stdout, "Git Tag 已删除")
		tagSuccess++
	}

	_, _ = fmt.Fprintf(stdout, "\n完成: Release 成功 %d, 失败 %d; Git Tag 成功 %d, 失败 %d, 跳过 %d\n", releaseSuccess, releaseFail, tagSuccess, tagFail, tagSkipped)
	if len(deleteErrs) > 0 {
		return fmt.Errorf("删除失败 %d 项:\n  - %s", len(deleteErrs), strings.Join(deleteErrs, "\n  - "))
	}
	return nil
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

// filterReleases 按清理模式筛选待删除的 Release，并跳过受保护版本。
func filterReleases(releases []Release, mode string, keep, days int, location *time.Location, protect, match *regexp.Regexp) []Release {
	sort.Slice(releases, func(i, j int) bool {
		ti, oki := parseCreatedAt(releases[i].CreatedAt, location)
		tj, okj := parseCreatedAt(releases[j].CreatedAt, location)
		if oki && okj {
			return ti.After(tj)
		}
		if oki != okj {
			return oki
		}
		return releases[i].CreatedAt > releases[j].CreatedAt
	})

	switch mode {
	case "by_count":
		var count int
		var toDelete []Release
		for _, rel := range releases {
			if protect != nil && protect.MatchString(rel.TagName) {
				continue
			}
			count++
			if count > keep {
				toDelete = append(toDelete, rel)
			}
		}
		return toDelete

	case "by_days":
		cutoff := time.Now().In(location).AddDate(0, 0, -days)
		var toDelete []Release
		for _, rel := range releases {
			if protect != nil && protect.MatchString(rel.TagName) {
				continue
			}
			created, ok := parseCreatedAt(rel.CreatedAt, location)
			if !ok {
				continue
			}
			if created.Before(cutoff) {
				toDelete = append(toDelete, rel)
			}
		}
		return toDelete

	default: // regex
		var toDelete []Release
		for _, rel := range releases {
			if protect != nil && protect.MatchString(rel.TagName) {
				continue
			}
			if match != nil && match.MatchString(rel.TagName) {
				toDelete = append(toDelete, rel)
			}
		}
		return toDelete
	}
}

// filterTags 按清理模式独立筛选待删除的 Git Tag，并跳过受保护版本。
func filterTags(tags []Tag, mode string, keep, days int, location *time.Location, protect, match *regexp.Regexp) []Tag {
	sort.Slice(tags, func(i, j int) bool {
		ti, oki := parseCreatedAt(tags[i].CreatedAt, location)
		tj, okj := parseCreatedAt(tags[j].CreatedAt, location)
		if oki && okj {
			return ti.After(tj)
		}
		if oki != okj {
			return oki
		}
		return tags[i].CreatedAt > tags[j].CreatedAt
	})

	switch mode {
	case "by_count":
		var count int
		var toDelete []Tag
		for _, tag := range tags {
			if protect != nil && protect.MatchString(tag.Name) {
				continue
			}
			count++
			if count > keep {
				toDelete = append(toDelete, tag)
			}
		}
		return toDelete

	case "by_days":
		cutoff := time.Now().In(location).AddDate(0, 0, -days)
		var toDelete []Tag
		for _, tag := range tags {
			if protect != nil && protect.MatchString(tag.Name) {
				continue
			}
			created, ok := parseCreatedAt(tag.CreatedAt, location)
			if !ok {
				continue
			}
			if created.Before(cutoff) {
				toDelete = append(toDelete, tag)
			}
		}
		return toDelete

	default: // regex
		var toDelete []Tag
		for _, tag := range tags {
			if protect != nil && protect.MatchString(tag.Name) {
				continue
			}
			if match != nil && match.MatchString(tag.Name) {
				toDelete = append(toDelete, tag)
			}
		}
		return toDelete
	}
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

// getEnv 读取环境变量，值为空时返回默认值。
func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
