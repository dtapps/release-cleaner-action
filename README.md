# release-cleaner（GitHub Action）

[![GitHub 访问](https://visitor-badge.laobi.icu/badge?page_id=github/dtapps/release-cleaner-action)](https://github.com/dtapps/release-cleaner-action) [![GitHub 最新版本](https://img.shields.io/github/v/release/dtapps/release-cleaner-action?style=flat)](https://github.com/dtapps/release-cleaner-action/releases) [![GitHub 距离上次发布](https://img.shields.io/github/release-date/dtapps/release-cleaner-action)](https://github.com/dtapps/release-cleaner-action) [![GHCR 拉取次数](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fghcr-badge.elias.eu.org%2Fapi%2Fdtapps%2Frelease-cleaner-action%2Frelease-cleaner-action&query=downloadCount&label=ghcr%20pulls&logo=docker&logoColor=white&color=2496ed)](https://github.com/dtapps/release-cleaner-action/pkgs/container/release-cleaner-action) [![GitHub Release 下载数](https://img.shields.io/github/downloads/dtapps/release-cleaner-action/total?logo=github&color=blue)](https://github.com/dtapps/release-cleaner-action/releases) [![GitHub 仓库年龄](https://img.shields.io/github/created-at/dtapps/release-cleaner-action)](https://github.com/dtapps/release-cleaner-action) [![Go 版本](https://img.shields.io/github/go-mod/go-version/dtapps/release-cleaner-action?style=flat)](https://go.dev/) [![许可证](https://img.shields.io/github/license/dtapps/release-cleaner-action?style=flat)](LICENSE)

自动清理 GitHub 仓库中的旧版本 Release，支持按数量、天数、数量与天数、正则匹配四种模式；开启 `delete_git_tag` 后，还会按相同规则独立清理 Git Tag。

## 功能特性

- 四种清理模式：按保留数量、按保留天数、按数量与天数、按正则匹配
- 保护名单：通过正则表达式保护重要版本不被误删
- 可选独立清理 Git Tag：开启后按相同规则单独筛选，支持只有 Tag 没有 Release 的版本
- 失败一致性：先删 Release 再删 Tag；同名 Release 删除失败时跳过对应 Git Tag，避免留下 Release 还在、Tag 已删的不一致状态
- 删除重试：同名 Release 刚删除成功时，删除对应 Git Tag 若失败会自动重试（最多 2 次，间隔 3 秒），规避 API 瞬时错误
- 预演模式：先列出要删除的版本，确认无误后再执行
- 失败即失败：API 请求、参数校验或删除失败都会以非零退出码结束工作流
- 免构建：Composite Action 运行时按平台（linux / darwin / windows）自动下载对应 Release 归档里的静态二进制

## 快速开始

### 前置条件

- 工作流所在仓库拥有 Releases 读写权限
- 在 `permissions` 中声明 `contents: write`（删除 Release 与 Git Tag 必需）

### 使用方法

在需要清理版本的工作流中添加：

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
      - name: 清理旧版本
        uses: dtapps/release-cleaner-action@main
        with:
          mode: by_count
          keep: 5
          protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
          dry_run: true
```

### 示例：只清理旧 nightly

下面的配置只把非正式版纳入 `by_count` 清理；`vX.Y.Z`、`latest`、`stable` 以及 `rc` / `beta` / `alpha` 版本会被 `protect` 保护，不会被误删。`dry_run` 必须显式写成 `false` 才会真正删除。

`continue-on-error: true` 表示清理步骤失败只记录日志、不会让整个 Job 失败，后续步骤会继续执行。

```yaml
permissions:
  contents: write

jobs:
  cleanup:
    runs-on: ubuntu-26.04
    steps:
      # protect 保住正式版、latest/stable 与 rc/beta/alpha，避免 by_count 误删非 nightly 版本；
      # dry_run 必须显式为 false，否则插件默认只列出待删除版本。
      - name: 清理旧 nightly（只保留最近 3 个）
        uses: dtapps/release-cleaner-action@main
        continue-on-error: true
        with:
          mode: by_count
          keep: 3
          protect: '^(v[0-9]+\.[0-9]+\.[0-9]+(-(rc|beta|alpha)[.-]?[0-9A-Za-z.-]*)?|latest|stable)$'
          delete_git_tag: true
          dry_run: false
```

## 参数说明

> 与 CNB 版参数一一对应，仅将 `settings:` 改为 `with:`。

| 参数             | 类型    | 默认值     | 说明                                                                                                                                                                                                          |
|------------------|---------|------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `cli_version`    | string  | `latest`   | 要执行的 CLI 版本，填 Release tag（如 `v1.2.3`）；`latest` 表示最新正式版                                                                                                                                     |
| `mode`           | string  | `by_count` | 清理模式：`by_count` / `by_days` / `by_count_days` / `regex`                                                                                                                                                  |
| `config_file`    | string  | 自动读取   | YAML 配置文件路径（仅 `.yml` / `.yaml`）；未传入时自动读取默认配置文件，不存在则忽略，详见下方「配置文件」                                                                                                    |
| `keep`           | number  | `5`        | `by_count` / `by_count_days` 模式下保留最近多少个版本，必须是非负整数                                                                                                                                         |
| `days`           | number  | `30`       | `by_days` / `by_count_days` 模式下保留多少天内的版本，必须是非负整数                                                                                                                                          |
| `regex`          | string  | `""`       | `regex` 模式下匹配要删除的版本名正则，模式为 `regex` 时必填                                                                                                                                                   |
| `protect`        | string  | 见下方     | 保护名单正则，匹配的版本不会被删除                                                                                                                                                                            |
| `prefix`         | string  | `""`       | 版本名称前缀；非空时只处理该前缀的 Release 与 Git Tag（如 `lib-`），且 `protect` / `regex` 匹配去掉前缀后的名称部分；为空时 `by_count` / `by_days` / `by_count_days` 自动跳过「前缀-v版本号」形式的子项目版本 |
| `delete_git_tag` | boolean | `false`    | 是否按相同规则独立清理 Git Tag（不可恢复）                                                                                                                                                                    |
| `dry_run`        | boolean | `true`     | 预演模式，只列出不执行删除                                                                                                                                                                                    |

GitHub 平台额外提供一个 `token` 参数，默认值为 `${{ github.token }}`，一般无需显式传入；如需使用 PAT 或其他 Token，可通过 `with.token` 覆盖。

默认保护正则：

```yaml
with:
  protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
```

## 配置文件

除 `with` 参数外，还可以用 YAML 配置文件管理参数。支持全局配置和按 `mode` 细分的配置，`modes` 中的同名参数会覆盖全局配置：

```yaml
# 全局配置（对所有模式生效）
protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
prefix: 'lib-'
delete_git_tag: false
dry_run: true

# 按 mode 细分的配置（覆盖全局配置）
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

`prefix` 只支持全局配置，写在 `modes` 下会报错。

参数优先级从高到低：

1. Action `with` 参数
2. 配置文件中 `modes` 下当前模式的配置
3. 配置文件中的全局配置
4. 内置默认值

未传 `config_file` 时依次读取 `.github/release-cleaner.yml`、`.github/release-cleaner.yaml`，也可用 `config_file` 指定其他路径（仅支持 `.yml` / `.yaml`）。配置文件是可选的：文件不存在时直接按内置默认值运行，不会报错；未知字段和未知模式名会被拒绝，避免拼写错误静默失效。根目录提供了三个示例：[release-cleaner.example.by-count.yml](release-cleaner.example.by-count.yml)、[release-cleaner.example.by-days.yml](release-cleaner.example.by-days.yml)、[release-cleaner.example.regex.yml](release-cleaner.example.regex.yml)。

## 清理模式详解

### by_count（按数量保留）

保留最近 N 个未受保护的版本，删除更早的版本。适合保持仓库整洁的场景。

```yaml
with:
  mode: by_count
  keep: 5
  protect: '^(v\d+\.\d+\.\d+|latest)$'
```

### by_days（按天数保留）

保留 N 天内的版本，删除更早的版本。适合按时间维度清理。时间筛选和日志日期优先使用环境变量 `TZ` 指定的时区，未设置时使用运行环境的本地时区，无法获取时回退到 UTC。

```yaml
with:
  mode: by_days
  days: 90
```

### by_count_days（数量与天数同时满足才删）

同时设置 `keep` 和 `days`：只有**既超出最近 N 个名额、又早于 D 天**的未受保护版本才会被删除。换句话说，版本只要满足「仍在最近 N 个内」或「仍在 D 天内」其中一个条件就会被保留，因此比单独使用 `by_count` 或 `by_days` 删得更少。受保护版本不占用保留名额。

```yaml
with:
  mode: by_count_days
  keep: 5
  days: 30
```

例如 `keep: 3`、`days: 15` 时：3 天内但排在第 4 位的版本会保留，排在第 4 位且已 25 天的版本才会删除。时间筛选与 `TZ` 时区的关系和 `by_days` 一致；开启 `delete_git_tag` 时，Git Tag 独立按同样的两个条件判断。

### regex（正则匹配）

删除所有匹配正则的版本。适合批量清理特定命名的测试版本。

```yaml
with:
  mode: regex
  regex: '^test-'
  protect: '^(v\d+\.\d+\.\d+)$'
```

### 按名称前缀清理子项目（prefix）

仓库里同时存在多个子项目的版本（如 `lib-v1.0.0-beta.4`、`cli-v2.0.0`）时，用 `prefix` 只清理指定前缀的版本，其余子项目完全不参与筛选。设置 `prefix: 'lib-'` 后：

- 只有名称以 `lib-` 开头的 Release 和 Git Tag 参与清理，其余版本即使缺少时间也不会导致任务报错。
- `protect` 和 `regex` 匹配的是去掉前缀后的名称部分：`protect: '^(v\d+\.\d+\.\d+|latest|stable)$'` 保护的是 `lib-v1.0.0`、`lib-latest` 等。
- `by_count` 的保留数量、`by_days` 的保留天数、`by_count_days` 的数量与天数都只统计前缀内的版本。

`prefix` 为空时也有兜底保护：`by_count` / `by_days` / `by_count_days` 会自动跳过名称符合「前缀-v版本号」形式的子项目版本（如 `lib-v1.0.0`、`cli-v2.0.0-beta.1`，裸版本 `v1.0.0` / `latest` / `stable` 不受影响），日志会标注跳过数量，避免批量清理误删子项目；`regex` 模式按显式正则匹配、不跳过（写 `^lib-` 就能删 `lib-` 开头的版本）。

```yaml
with:
  mode: by_count
  keep: 5
  prefix: 'lib-'
  protect: '^(v\d+\.\d+\.\d+|latest|stable)$'
  dry_run: true
```

### Release 与 Git Tag 数量不一致

开启 `delete_git_tag: true` 后，Release 和 Git Tag 会分别获取、分别按相同的 `prefix` / `mode` / `keep` / `days` / `regex` / `protect` 规则筛选并删除，不会按列表下标或数量强行配对。因此，只有 Tag 没有 Release 的版本也会参与清理。

`by_count`、`by_days` 和 `by_count_days` 模式下，同名 Tag 优先使用 Release 的创建时间；没有对应 Release 的 Tag 使用其指向提交的提交时间。若未受保护的 Tag 无法获取时间，任务会报错停止，避免误删。

## 输出

运行开始前会把解析后的输入参数（含每个参数的来源：ci / mode 配置 / 全局配置 / 默认值）打印到标准错误输出，便于核对优先级是否生效；`token` 只显示是否已设置（`******`），不回显内容。

## 安全建议

### 首次使用务必开启预演模式

```yaml
with:
  dry_run: true
```

运行后查看日志，确认列出的版本都是你想删除的，再将 `dry_run` 改为 `false`。

### 保护名单要兜底

`protect` 参数至少要包含正式版命名规范，防止误删生产版本：

```yaml
with:
  protect: '^(v\d+\.\d+\.\d+|latest|stable|release-.*)$'
```

### 独立清理 Git Tag

开启 `delete_git_tag` 后，Git Tag 会按相同规则独立清理，包括没有对应 Release 的孤立 Tag。删除 Git Tag 是不可恢复的操作，建议只在清理测试版本时开启：

```yaml
with:
  delete_git_tag: false
```

## 常见问题

### Q: 为什么运行后什么都没删？

可能原因：

1. `dry_run: true`，处于预演模式
2. 所有版本都匹配了 `protect` 保护正则
3. 仓库中没有可清理的 Release 或 Git Tag（未开启 `delete_git_tag` 时只检查 Release）

### Q: 提示 403 Forbidden？

Token 权限不足。请在 Job 或 Workflow 中声明 `permissions: contents: write`，并确认工作流触发的 Token 具备仓库写权限。若仓库受保护分支策略限制，可改用具备写权限的 PAT 并通过 `with.token` 传入。

### Q: 插件失败了会怎样？

参数非法、API 请求失败或删除失败都会输出错误信息并以非零退出码结束，工作流会标记为失败，不会被误判为成功。

### Q: 如何定时清理？

配合 GitHub Actions 的 `schedule` 触发器：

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
      - name: 定期清理
        uses: dtapps/release-cleaner-action@main
        with:
          mode: by_days
          days: 30
          dry_run: false
```

## 开发指南

### 本地构建

需要 Go 1.27.4 及以上版本。

```bash
git clone https://github.com/dtapps/release-cleaner-action
cd release-cleaner-action
go build -o cleanup .
```

### 作为 Go 库使用

核心清理逻辑位于 [pkg/cleaner](pkg/cleaner)，不读取 GitHub Actions 环境变量，也不加载配置文件；仓库、参数和 GitHub 客户端全部通过 `cleaner.Options` 传入，可以直接被其他 Go 程序引用。根包只有 [main.go](main.go) 和 [config.go](config.go) 两个源文件：[main.go](main.go) 负责时区准备、流程组装、输出与失败退出，[config.go](config.go) 负责环境变量和配置文件解析。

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
		Mode:      cleaner.ModeByCount, // 或 cleaner.ModeByDays / cleaner.ModeByCountDays / cleaner.ModeRegex
		Keep:      5,
		Protect:   `^(v\d+\.\d+\.\d+|latest|stable)$`,
		Prefix:    "lib-", // 可选，只清理该前缀的版本；为空时不做前缀过滤
		DeleteTag: true,
		DryRun:    true,
		Location:  time.Local,
		Output:    os.Stdout,
	})
	if err != nil {
		return err
	}
	fmt.Printf("Release 删除 %d 个，Git Tag 删除 %d 个\n", result.ReleaseDeleted, result.TagDeleted)
	return nil
}
```

`Run` 返回的 `Result` 包含计划删除的版本和执行计数；`Protect` 留空表示不保护任何版本，`Keep` / `Days` 必须是非负整数。配置文件的读取与优先级合并仍由 Action 入口负责，库调用方可以自行决定参数来源。

### 本地测试

本地直接编译运行：

```bash
go build -o release-cleaner .
INPUT_TOKEN=your_token \
GITHUB_REPOSITORY=your_org/your_repo \
INPUT_MODE=by_count \
INPUT_KEEP=5 \
INPUT_DRY_RUN=true \
./release-cleaner
```

> Composite Action 会在运行步骤里把 `with:` 参数注入为 `INPUT_<参数名大写>` 环境变量（与 Docker Action 的规则一致），本地直跑时按此规则设置即可。

## 许可证

MIT License

## Star 走势

[![Star 走势](https://api.star-history.com/chart?repos=dtapps/release-cleaner-action&type=date&legend=top-left)](https://www.star-history.com/?repos=dtapps%2Fskills&type=date&legend=top-left)

## 下载量统计图

[![下载量统计图](https://release-monitor.com/chart/dtapps/release-cleaner-action.svg?stable=5)](https://release-monitor.com/#/dtapps/release-cleaner-action)
