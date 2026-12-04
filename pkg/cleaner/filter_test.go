package cleaner

import (
	"fmt"
	"reflect"
	"regexp"
	"testing"
	"time"
)

func TestFilterReleasesByDaysAndRegex(t *testing.T) {
	protect := regexp.MustCompile(`^(v2|test-protected)$`)
	match := regexp.MustCompile(`^test-`)

	t.Run("by_days deletes unprotected releases older than cutoff", func(t *testing.T) {
		releases := []Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "v2", CreatedAt: "2020-01-01T00:00:00Z"},
			{ID: 3, TagName: "test-1", CreatedAt: "2024-03-01T00:00:00Z"},
		}
		got := filterReleases(releases, ModeByDays, 0, 30, time.UTC, protect, nil)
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
		if got := filterReleases(releases, ModeByDays, 0, 30, time.UTC, nil, nil); len(got) != 0 {
			t.Fatalf("by_days toDelete = %v, want empty", got)
		}
	})

	t.Run("regex deletes matching unprotected releases", func(t *testing.T) {
		releases := []Release{
			{ID: 1, TagName: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{ID: 2, TagName: "test-1", CreatedAt: "2024-03-01T00:00:00Z"},
			{ID: 3, TagName: "test-protected", CreatedAt: "2024-04-01T00:00:00Z"},
		}
		got := filterReleases(releases, ModeRegex, 0, 0, time.UTC, protect, match)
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
		got := filterTags(tags, ModeByDays, 0, 30, time.UTC, protect, nil)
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
		if got := filterTags(tags, ModeByDays, 0, 30, time.UTC, nil, nil); len(got) != 0 {
			t.Fatalf("by_days toDelete = %v, want empty", got)
		}
	})

	t.Run("regex deletes matching unprotected tags", func(t *testing.T) {
		tags := []Tag{
			{Name: "v1", CreatedAt: "2024-01-01T00:00:00Z"},
			{Name: "test-1", CreatedAt: "2024-03-01T00:00:00Z"},
			{Name: "test-protected", CreatedAt: "2024-04-01T00:00:00Z"},
		}
		got := filterTags(tags, ModeRegex, 0, 0, time.UTC, protect, match)
		var names []string
		for _, tag := range got {
			names = append(names, tag.Name)
		}
		if !reflect.DeepEqual(names, []string{"test-1"}) {
			t.Fatalf("regex toDelete = %v, want [test-1]", names)
		}
	})
}

func Example_filterTags() {
	tags := []Tag{
		{Name: "v1.0.0", CreatedAt: "2024-01-01T00:00:00Z"},
		{Name: "v2.0.0", CreatedAt: "2024-02-01T00:00:00Z"},
		{Name: "v3.0.0", CreatedAt: "2024-03-01T00:00:00Z"},
	}
	for _, tag := range filterTags(tags, ModeByCount, 1, 0, time.UTC, nil, nil) {
		fmt.Println(tag.Name)
	}
	// Output:
	// v2.0.0
	// v1.0.0
}
