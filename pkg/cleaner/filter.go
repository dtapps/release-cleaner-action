package cleaner

import (
	"regexp"
	"sort"
	"time"
)

// Release 是清理时需要的 Release 精简信息。
type Release struct {
	ID        int64  `json:"id"`
	TagName   string `json:"tag_name"`
	CreatedAt string `json:"created_at"`
}

// Tag 是清理时需要的 Git Tag 精简信息。
type Tag struct {
	Name      string    `json:"name"`
	Commit    TagCommit `json:"commit"`
	CreatedAt string    `json:"-"`
}

// TagCommit 是 Tag 指向的提交信息。
type TagCommit struct {
	SHA string `json:"sha"`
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
	case ModeByCount:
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

	case ModeByDays:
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

	case ModeByCountDays:
		// 两个条件同时满足才删除：既超出 keep 名额，又早于 days 天。
		cutoff := time.Now().In(location).AddDate(0, 0, -days)
		var count int
		var toDelete []Release
		for _, rel := range releases {
			if protect != nil && protect.MatchString(rel.TagName) {
				continue
			}
			count++
			if count <= keep {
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
	case ModeByCount:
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

	case ModeByDays:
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

	case ModeByCountDays:
		// 两个条件同时满足才删除：既超出 keep 名额，又早于 days 天。
		cutoff := time.Now().In(location).AddDate(0, 0, -days)
		var count int
		var toDelete []Tag
		for _, tag := range tags {
			if protect != nil && protect.MatchString(tag.Name) {
				continue
			}
			count++
			if count <= keep {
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
