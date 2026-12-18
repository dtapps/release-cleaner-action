package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/dtapps/release-cleaner-action/pkg/cleaner"
	"github.com/google/go-github/v93/github"
)

// version 版本号，打包时通过 ldflags 注入（RawVersion）。
var version = "dev"

// main 启动清理任务，并在失败时输出错误并退出。
func main() {
	printTimeInfo(os.Stdout)
	if err := run(os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "错误: %v\n", err)
		os.Exit(1)
	}
}

// run 读取并校验参数，交由 cleaner 包完成 Release 与可选的 Git Tag 清理。
func run(stdout, stderr io.Writer) error {
	s, err := readSettings()
	if err != nil {
		return err
	}
	printSettings(stderr, s)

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
	_, err = cleaner.Run(ctx, cleaner.Options{
		Client:    client,
		Owner:     owner,
		Repo:      repo,
		Mode:      s.mode,
		Keep:      s.keep,
		Days:      s.days,
		Regex:     s.regexPattern,
		Protect:   s.protectPattern,
		Prefix:    s.prefix,
		DeleteTag: s.deleteTag,
		DryRun:    s.dryRun,
		Location:  location,
		Output:    stdout,
	})
	return err
}

// localLocation 优先使用 TZ，其次使用系统本地时区，均不可用时回退 UTC。
func localLocation() *time.Location {
	if name := strings.TrimSpace(os.Getenv("TZ")); name != "" {
		if location, err := time.LoadLocation(strings.TrimPrefix(name, ":")); err == nil {
			return location
		}
		return time.UTC
	}
	if time.Local != nil {
		return time.Local
	}
	return time.UTC
}

// printTimeInfo 打印当前时间和时区。
func printTimeInfo(w io.Writer) {
	location := localLocation()
	now := time.Now().In(location)
	_, _ = fmt.Fprintf(w, "当前时间: %s，时区: %s (%s)\n", now.Format(time.DateTime), location, now.Format("Z07:00"))
}
