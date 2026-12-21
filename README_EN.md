# release-cleaner (GitHub Action)

[![GitHub Visits](https://visitor-badge.laobi.icu/badge?page_id=github/dtapps/release-cleaner-action)](https://github.com/dtapps/release-cleaner-action) [![GitHub Latest Release](https://img.shields.io/github/v/release/dtapps/release-cleaner-action?style=flat)](https://github.com/dtapps/release-cleaner-action/releases) [![GitHub Time Since Last Release](https://img.shields.io/github/release-date/dtapps/release-cleaner-action)](https://github.com/dtapps/release-cleaner-action) [![GHCR Pulls](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fghcr-badge.elias.eu.org%2Fapi%2Fdtapps%2Frelease-cleaner-action%2Frelease-cleaner-action&query=downloadCount&label=ghcr%20pulls&logo=docker&logoColor=white&color=2496ed)](https://github.com/dtapps/release-cleaner-action/pkgs/container/release-cleaner-action) [![GitHub Release Downloads](https://img.shields.io/github/downloads/dtapps/release-cleaner-action/total?logo=github&color=blue)](https://github.com/dtapps/release-cleaner-action/releases) [![GitHub Repository Age](https://img.shields.io/github/created-at/dtapps/release-cleaner-action)](https://github.com/dtapps/release-cleaner-action) [![Go Version](https://img.shields.io/github/go-mod/go-version/dtapps/release-cleaner-action?style=flat)](https://go.dev/) [![License](https://img.shields.io/github/license/dtapps/release-cleaner-action?style=flat)](LICENSE)

Automatically clean up old Releases in a GitHub repository. Four cleanup modes are supported: by count, by retention days, by count and days, and by regex. When `delete_git_tag` is enabled, Git Tags are also cleaned up independently using the same rules.

## Features

- Four cleanup modes: keep the latest N, keep versions within N days, keep versions satisfying both limits, and regex matching
- Protection list: keep important versions from being deleted by matching them with a regular expression
- Optional independent Git Tag cleanup: when enabled, tags are filtered independently by the same rules, including tag-only versions with no matching Release
- Failure consistency: Releases are deleted before Tags; if deleting a Release fails, its same-named Tag is skipped to avoid leaving a Tag deleted while the Release still exists
- Deletion retry: if deleting a Git Tag fails right after its same-named Release was deleted successfully, the Tag deletion is retried up to 2 times with 3-second intervals to work around transient API errors
- Dry-run mode: list the versions that would be deleted before actually deleting anything
- Fail on error: API request failures, invalid parameters, or deletion failures all terminate the workflow with a non-zero exit code
- No build required: the composite Action downloads the static binary for the runner platform (linux / darwin / windows) from the matching Release archive

## Quick Start

### Prerequisites

- The repository running the workflow has read/write access to Releases
- `contents: write` is declared in `permissions` (required for deleting Releases and Git Tags)

### Usage

Add the following step to the workflow that needs cleanup:

```yaml
name: Cleanup Releases

on:
  schedule:
    - cron: '0 3 * * 0'
  workflow_dispatch:

permissions:
  contents: write

jobs:
  cleanup:
    runs-on: ubuntu-26.04
    steps:
      - name: Clean up old releases
        uses: dtapps/release-cleaner-action@main
        with:
          mode: by_count
          keep: 5
          protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
          dry_run: true
```

### Example: Clean Up Only Old Nightlies

This configuration only includes non-release versions in `by_count` cleanup. `vX.Y.Z`, `latest`, `stable`, and `rc` / `beta` / `alpha` versions are protected by `protect` and will never be deleted by accident. `dry_run` must be explicitly set to `false` before anything is actually deleted.

`continue-on-error: true` means a failure of the cleanup step is only logged and does not fail the whole job, so subsequent steps still run.

```yaml
permissions:
  contents: write

jobs:
  cleanup:
    runs-on: ubuntu-26.04
    steps:
      # protect keeps stable versions, latest/stable and rc/beta/alpha so that
      # by_count never deletes non-nightly versions; dry_run must be explicitly
      # false, otherwise the action only lists the versions to be deleted.
      - name: Clean up old nightlies (keep the latest 3)
        uses: dtapps/release-cleaner-action@main
        continue-on-error: true
        with:
          mode: by_count
          keep: 3
          protect: '^(v[0-9]+\.[0-9]+\.[0-9]+(-(rc|beta|alpha)[.-]?[0-9A-Za-z.-]*)?|latest|stable)$'
          delete_git_tag: true
          dry_run: false
```

## Parameters

> These parameters correspond one-to-one with the CNB version; only `settings:` is replaced by `with:`.

| Parameter        | Type    | Default       | Description                                                                                                                                                                                                                                                                                        |
|------------------|---------|---------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `cli_version`    | string  | `latest`      | CLI version to run, a Release tag such as `v1.2.3`; `latest` means the latest stable release                                                                                                                                                                                                       |
| `mode`           | string  | `by_count`    | Cleanup mode: `by_count` / `by_days` / `by_count_days` / `regex`                                                                                                                                                                                                                                   |
| `config_file`    | string  | Auto-detected | YAML config file path (`.yml` / `.yaml` only); when omitted, the default config file is read and a missing file is ignored (see "Config File")                                                                                                                                                     |
| `keep`           | number  | `5`           | In `by_count` / `by_count_days` mode, how many recent versions to keep; must be a non-negative integer                                                                                                                                                                                             |
| `days`           | number  | `30`          | In `by_days` / `by_count_days` mode, how many days of versions to keep; must be a non-negative integer                                                                                                                                                                                             |
| `regex`          | string  | `""`          | In `regex` mode, the regex matching version names to delete; required when `mode` is `regex`                                                                                                                                                                                                       |
| `protect`        | string  | see below     | Protection regex; matching versions are never deleted                                                                                                                                                                                                                                              |
| `prefix`         | string  | `""`          | Version name prefix; when non-empty only Releases and Git Tags with this prefix are handled (e.g. `lib-`), and `protect` / `regex` match the name with the prefix stripped; when empty, `by_count` / `by_days` / `by_count_days` automatically skip sub-project versions of the form `prefix-vX.Y` |
| `delete_git_tag` | boolean | `false`       | Whether to clean up Git Tags independently with the same rules (irreversible)                                                                                                                                                                                                                      |
| `dry_run`        | boolean | `true`        | Dry-run mode: list versions only, do not delete them                                                                                                                                                                                                                                               |

On GitHub, an additional `token` parameter is available. It defaults to `${{ github.token }}` and normally does not need to be set; use `with.token` to override it with a PAT or another token.

Default protection regex:

```yaml
with:
  protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
```

## Config File

In addition to `with` parameters, you can manage parameters with a YAML config file. Global configuration and per-`mode` configuration are both supported; parameters under `modes` override the global configuration with the same name:

```yaml
# Global configuration (applies to all modes)
protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
prefix: 'lib-'
delete_git_tag: false
dry_run: true

# Per-mode configuration (overrides global configuration)
modes:
  by_count:
    keep: 3
  by_days:
    days: 90
  by_count_days:
    keep: 5
    days: 30
  regex:
    regex: '^test-'
```

`prefix` is only supported in the global configuration; placing it under `modes` is an error.

Parameter priority, from highest to lowest:

1. Action `with` parameters
2. The current mode's configuration under `modes` in the config file
3. Global configuration in the config file
4. Built-in defaults

When `config_file` is omitted, `.github/release-cleaner.yml` is read first, then `.github/release-cleaner.yaml`; use `config_file` to specify another path (only `.yml` / `.yaml` are supported). The config file is optional: if it does not exist, built-in defaults are used and no error is reported. Unknown fields and unknown mode names are rejected so that typos cannot silently take effect. Three examples are provided in the repository root: [release-cleaner.example.by-count.yml](release-cleaner.example.by-count.yml), [release-cleaner.example.by-days.yml](release-cleaner.example.by-days.yml), and [release-cleaner.example.regex.yml](release-cleaner.example.regex.yml).

## Cleanup Modes

### by_count (Keep by Count)

Keeps the N most recent unprotected versions and deletes older ones. Suitable for keeping a repository tidy.

```yaml
with:
  mode: by_count
  keep: 5
  protect: '^(v\d+\.\d+\.\d+|latest)$'
```

### by_days (Keep by Days)

Keeps versions created within N days and deletes older ones. Suitable for time-based cleanup. Time filtering and log dates prefer the time zone specified by the `TZ` environment variable, then fall back to the runtime's local time zone, and finally to UTC if it cannot be determined.

```yaml
with:
  mode: by_days
  days: 90
```

### by_count_days (delete only when both limits are exceeded)

Set both `keep` and `days`: an unprotected version is deleted only when it is **both beyond the most recent N and older than D days**. In other words, a version is kept if it satisfies either "within the latest N" or "within D days", so this mode deletes fewer versions than `by_count` or `by_days` alone. Protected versions never consume the keep quota.

```yaml
with:
  mode: by_count_days
  keep: 5
  days: 30
```

With `keep: 3` and `days: 15`, a version that is only 3 days old but ranked 4th is kept, while a version ranked 4th and 25 days old is deleted. Time filtering uses the same `TZ` time-zone rules as `by_days`. With `delete_git_tag` enabled, Git Tags are checked independently with the same two conditions.

### regex (Regex Matching)

Deletes all versions whose names match the regex. Suitable for bulk cleanup of specifically named test versions.

```yaml
with:
  mode: regex
  regex: '^test-'
  protect: '^(v\d+\.\d+\.\d+)$'
```

### Clean Up Sub-Projects by Name Prefix (prefix)

When a repository contains versions of several sub-projects (e.g. `lib-v1.0.0-beta.4`, `cli-v2.0.0`), use `prefix` to clean up only versions with the given prefix; other sub-projects are not considered at all. With `prefix: 'lib-'`:

- Only Releases and Git Tags whose names start with `lib-` are cleaned up; other versions never cause errors, even if their times cannot be determined.
- `protect` and `regex` match the name with the prefix stripped: `protect: '^(v\d+\.\d+\.\d+|latest|stable)$'` protects `lib-v1.0.0`, `lib-latest`, etc.
- The keep count of `by_count`, the keep days of `by_days`, and both limits of `by_count_days` only count versions within the prefix.

When `prefix` is empty there is a fallback protection: `by_count` / `by_days` / `by_count_days` automatically skip sub-project versions whose names match the `prefix-vX.Y` form (e.g. `lib-v1.0.0`, `cli-v2.0.0-beta.1`; bare `v1.0.0` / `latest` / `stable` are unaffected) and log the number skipped, so bulk cleanup does not delete sub-projects by accident. `regex` mode matches the explicit regex and does not skip (writing `^lib-` deletes versions starting with `lib-`).

```yaml
with:
  mode: by_count
  keep: 5
  prefix: 'lib-'
  protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
  dry_run: true
```

### Unequal Numbers of Releases and Git Tags

When `delete_git_tag: true` is set, Releases and Git Tags are fetched separately and each is filtered and deleted by the same `prefix` / `mode` / `keep` / `days` / `regex` / `protect` rules. Versions are never paired by list index or count, so tag-only versions are also included in cleanup.

In `by_count`, `by_days` and `by_count_days` modes, a Tag with the same name as a Release uses the Release's creation time first; a Tag without a matching Release uses the commit time of the commit it points to. If the time of an unprotected Tag cannot be determined, the task stops with an error to avoid accidental deletion.

## Output

Before a run starts, the resolved input parameters (including the source of each parameter: ci / mode config / global config / default) are printed to standard error so you can verify that precedence works as expected; `token` only shows whether it is set (`******`), never its content.

## Safety Recommendations

### Always Start with Dry-Run Mode

```yaml
with:
  dry_run: true
```

Review the log and confirm that every listed version is one you actually want to delete, then change `dry_run` to `false`.

### Always Have a Fallback in the Protection List

Your `protect` regex should at least cover your production version naming scheme to prevent accidental deletion of production releases:

```yaml
with:
  protect: '^(v\d+\.\d+\.\d+|latest|stable|release-.*)$'
```

### Clean Up Git Tags Independently

When `delete_git_tag` is enabled, Git Tags are cleaned up independently by the same rules, including orphaned tags with no corresponding Release. Deleting Git Tags is irreversible, so only enable this for cleaning up test versions:

```yaml
with:
  delete_git_tag: false
```

## FAQ

### Q: Why did nothing get deleted?

Possible reasons:

1. `dry_run: true` is set, so the action is in dry-run mode
2. All versions match the `protect` protection regex
3. There are no Releases or Git Tags to clean up (without `delete_git_tag`, only Releases are checked)

### Q: Why do I get 403 Forbidden?

The token lacks sufficient permissions. Declare `permissions: contents: write` in the job or workflow and make sure the token used by the workflow has write access to the repository. If the repository has protected branch policies, you can use a PAT with write permissions and pass it via `with.token`.

### Q: What happens if the action fails?

Invalid parameters, failed API requests, or failed deletions print an error message and terminate with a non-zero exit code. The workflow is marked as failed and is never mistaken for a success.

### Q: How do I clean up on a schedule?

Use the GitHub Actions `schedule` trigger:

```yaml
on:
  schedule:
    - cron: '0 3 * * 0'

permissions:
  contents: write

jobs:
  cleanup:
    runs-on: ubuntu-26.04
    steps:
      - name: Scheduled cleanup
        uses: dtapps/release-cleaner-action@main
        with:
          mode: by_days
          days: 30
          dry_run: false
```

## Development Guide

### Build Locally

Requires Go 1.27.4 or newer.

```bash
git clone https://github.com/dtapps/release-cleaner-action
cd release-cleaner-action
go build -o cleanup .
```

### Use as a Go Library

The core cleanup logic lives in [pkg/cleaner](pkg/cleaner). It does not read GitHub Actions environment variables or load a config file; the repository, parameters, and GitHub client are all supplied through `cleaner.Options`, so it can be referenced directly by other Go programs. The root package has only two source files: [main.go](main.go) and [config.go](config.go). [main.go](main.go) handles time zone preparation, flow assembly, output, and failure exits; [config.go](config.go) handles environment variable and config file parsing.

```go
import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/dtapps/release-cleaner-action/pkg/cleaner"
	"github.com/google/go-github/v93/github"
)

func cleanup(ctx context.Context, token string) error {
	client, err := github.NewClient(github.WithAuthToken(token))
	if err != nil {
		return err
	}

	result, err := cleaner.Run(ctx, cleaner.Options{
		Client:    client,
		Owner:     "dtapps",
		Repo:      "release-cleaner-action",
		Mode:      cleaner.ModeByCount, // or cleaner.ModeByDays / cleaner.ModeByCountDays / cleaner.ModeRegex
		Keep:      5,
		Protect:   `^(v\d+\.\d+\.\d+|latest|stable)$`,
		Prefix:    "lib-", // optional: only handle versions with this prefix; empty means no prefix filter
		DeleteTag: true,
		DryRun:    true,
		Location:  time.Local,
		Output:    os.Stdout,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Releases deleted: %d, Git Tags deleted: %d\n", result.ReleaseDeleted, result.TagDeleted)
	return nil
}
```

The `Result` returned by `Run` contains the versions planned for deletion and execution counts. An empty `Protect` means no versions are protected, and `Keep` / `Days` must be non-negative integers. Reading the config file and merging parameter precedence are handled by the Action entry point; library callers can decide where parameters come from themselves.

### Test Locally

Build and run locally:

```bash
go build -o release-cleaner .
INPUT_TOKEN=your_token \
GITHUB_REPOSITORY=your_org/your_repo \
INPUT_MODE=by_count \
INPUT_KEEP=5 \
INPUT_DRY_RUN=true \
./release-cleaner
```

> The composite Action injects `with:` parameters as `INPUT_<PARAMETER_NAME_IN_UPPERCASE>` environment variables in its run steps (same rule as a Docker Action). Set them accordingly when running locally.

## License

MIT License

## Star History

[![Star History](https://api.star-history.com/chart?repos=dtapps/release-cleaner-action&type=date&legend=top-left)](https://www.star-history.com/?repos=dtapps%2Fskills&type=date&legend=top-left)

## Downloads Chart

[![Downloads Chart](https://release-monitor.com/chart/dtapps/release-cleaner-action.svg?stable=5)](https://release-monitor.com/#/dtapps/release-cleaner-action)
