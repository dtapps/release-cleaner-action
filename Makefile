# 设置默认目标
.DEFAULT_GOAL := setup

# 环境变量优先级高于 .env：include 的赋值会覆盖环境值，先暂存一份
ifeq ($(origin GIT_REMOTE),environment)
    GIT_REMOTE_ENV := $(GIT_REMOTE)
endif

# 加载 .env 文件（如果存在）
ifneq (,$(wildcard ./.env))
    include .env
    export
endif

ifneq ($(GIT_REMOTE_ENV),)
    GIT_REMOTE := $(GIT_REMOTE_ENV)
endif

# 同步/推送目标远程，逗号分隔：GIT_REMOTE=origin,github,gitlab
# 可通过 .env / 环境变量 / 命令行覆盖，未配置时默认 origin。
GIT_REMOTE ?= origin
export GIT_REMOTE

# 默认目标
help: ## 显示帮助信息
	@echo "开发命令"
	@echo ""
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | sort | \
		awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-20s\033[0m %s\n", $$1, $$2}'

setup: deps ## 一键设置项目（默认执行）
	@echo "🎉 Project setup completed!"

.PHONY: deps
deps: deps-go ## 安装全部依赖
	@echo "[Deps] 完成。"

.PHONY: deps-go
deps-go: ## 安装全部 Go 依赖
	@echo "[Deps] 安装 Go 模块依赖..."
	go mod tidy
	go mod download

.PHONY: update-deps
update-deps: update-deps-go ## 更新全部依赖
	@echo "[Deps] 完成。"

.PHONY: update-deps-go
update-deps-go: ## 更新全部 Go 依赖
	@echo "[Deps] 更新 Go 模块依赖..."
	go get -u ./...
	go mod tidy

#####################
## 格式化 相关
#####################

.PHONY: format-go ## 格式化后端文件
format-go:
	@echo "[Format] 格式化后端文件 (GO)..."
	gofmt -w -s .
	go fmt ./...
	go fix ./...

.PHONY: format-yaml ## 格式化 YAML 文件
format-yaml:
	@bash scripts/format.sh yaml

.PHONY: format-json ## 格式化严格 JSON 文件（gojq）
format-json:
	@bash scripts/format.sh json

.PHONY: format-json5 ## 格式化 JSON5 文件（jsonfmt，保留注释 / 无引号 key / 尾逗号）
format-json5:
	@bash scripts/format.sh json5

.PHONY: format-sql ## 格式化 SQL 文件
format-sql:
	@bash scripts/format.sh sql

.PHONY: format-markdown ## 格式化 Markdown 文件
format-markdown:
	@bash scripts/format.sh markdown

.PHONY: format-docker ## 格式化 Dockerfile 文件
format-docker:
	@bash scripts/format.sh docker

.PHONY: format-shell ## 格式化 Shell 脚本
format-shell:
	@bash scripts/format.sh shell

.PHONY: format ## 格式化/修复项目
format: fetch-scripts format-go format-yaml format-json format-json5 format-sql format-markdown format-docker format-shell

#####################
## 检查 / 测试 相关
#####################

# 统一定义构建命令
# CGO_ENABLED=0: 禁用 CGO，实现完全静态链接
# CGO_ENABLED=1: 启用 CGO，实现动态链接
LINT_ENV = CGO_ENABLED=0

# 定义 Lint 过程中需要激活的 Go Build Tags
LINT_TAGS = goolm,stdjson,purego

# Lint 扫描的目标平台，默认当前平台；CI 通过 LINT_PLATFORMS=... 覆盖为全平台
LINT_PLATFORMS ?= $(shell go env GOOS)/$(shell go env GOARCH)

# -printf=false 关闭 printf 分析，避免 i18n.T() 作日志 format 时触发错误
.PHONY: check-go-vet
check-go-vet: ## 运行 Go 静态检查
	@echo "[Check] -> 运行 Go vet 静态检查 (Tags: $(LINT_TAGS))..."
	$(LINT_ENV) go vet -tags=$(LINT_TAGS) -printf=false ./...

.PHONY: check-go-lint
check-go-lint: ## 运行 Go lint 扫描
	@echo "[Check] -> 运行 Go lint 扫描 (平台: $(LINT_PLATFORMS), Tags: $(LINT_TAGS))..."
	@for os_arch in $(LINT_PLATFORMS); do \
		os=$$(echo $$os_arch | cut -d'/' -f1); \
		arch=$$(echo $$os_arch | cut -d'/' -f2); \
		echo "  -> $$os 平台 ($$arch)"; \
		$(LINT_ENV) GOOS=$$os GOARCH=$$arch golangci-lint fmt; \
		$(LINT_ENV) GOOS=$$os GOARCH=$$arch golangci-lint run --build-tags $(LINT_TAGS); \
	done

.PHONY: check-go-fix
check-go-fix: ## 运行 Go fix 问题
	@echo "[Check] -> 运行 Go fix 问题 (Tags: $(LINT_TAGS))..."
	$(LINT_ENV) golangci-lint run --fix --build-tags $(LINT_TAGS)

.PHONY: check-go-test
check-go-test: ## 运行 Go 单元测试
	@echo "[Check] -> 运行 Go 单元测试 (Tags: $(LINT_TAGS))..."
	$(LINT_ENV) go test -tags=$(LINT_TAGS) $(GO_COVER_TEST_FLAGS) $(GO_COVER_SCAN)

.PHONY: check-go-vuln
check-go-vuln: ## 运行 Go 依赖漏洞检查
	@echo "[Check] -> 运行 Go 依赖漏洞检查 (Tags: $(LINT_TAGS))..."
	$(LINT_ENV) govulncheck -tags=$(LINT_TAGS) -scan=package -show verbose ./...

.PHONY: check-go
check-go: check-go-vet check-go-lint check-go-fix check-go-test check-go-vuln ## 检查后端项目

.PHONY: check
check: check-go ## 检查/测试项目

#####################
## 更新 / 拉取 / 推送 相关
#####################

.PHONY: sync
sync: ## 按 GIT_REMOTE 顺序先全部拉取合并，再统一推送（保留本地未提交改动）
	@IFS=,; for r in $$GIT_REMOTE; do \
		git fetch "$$r" && git merge --ff-only "$$r/main" || exit 1; \
	done
	@IFS=,; for r in $$GIT_REMOTE; do git push "$$r" HEAD || exit 1; done
	@echo "同步完成！"

.PHONY: push
push: ## 推送到所有远程仓库
	@IFS=,; for r in $$GIT_REMOTE; do git push "$$r" HEAD || exit 1; done
	@echo "推送完成！"

.PHONY: push-force
push-force: ## 强制推送到所有远程仓库（忽略冲突）
	@IFS=,; for r in $$GIT_REMOTE; do git push --force "$$r" HEAD || exit 1; done
	@echo "强制推送完成！"

#####################
## 测试覆盖率 相关
#####################

# ── 清单配置：新增目录 / 生成代码只改这里，下面的命令不散落路径 ──────────────
# Go 扫描范围：业务代码全在 internal/ 下，cmd/ 只是可执行入口，不计入分母。
GO_COVER_SCAN = ./...
# Go 排除目录（包路径前缀，空格分隔）：计入会把指标压到接近 0。
GO_COVER_EXCLUDE = 
# 关闭 vet 检查，加快测试与覆盖率统计速度
GO_COVER_TEST_FLAGS = -vet=off

# -coverpkg 只收「扫描范围内且不在排除列表」的包。用 $$(...) 让 go list 在配方执行时才跑，
# 避免任何 make 目标都触发一次包扫描；grep 参数由排除列表生成，加目录不用改命令。
GO_COVER_EXCLUDE_ARGS = $(foreach d,$(GO_COVER_EXCLUDE),-e '$(d)')
GO_COVER_PKGS = $$(go list $(GO_COVER_SCAN) | grep -v $(GO_COVER_EXCLUDE_ARGS) | paste -sd, -)
GO_COVER_ARGS = $(GO_COVER_TEST_FLAGS) -coverpkg=$(GO_COVER_PKGS) -coverprofile=coverage.out $(GO_COVER_SCAN)

.PHONY: cover-go
cover-go: ## Go 覆盖率（golang 格式）→ coverage.out；CNB 的 testing:coverage 与 Codecov 都读这份
	@echo "[Coverage] Go 测试覆盖率 → coverage.out"
	go test $(GO_COVER_ARGS)
	go tool cover -func=coverage.out

.PHONY: junit-go
junit-go: ## Go 覆盖率 + JUnit（Codecov Test Analytics 用），依赖 CI 镜像预装的 gotestsum
	@echo "[Coverage] Go 测试 → coverage.out + go-test-report.xml"
	gotestsum --junitfile go-test-report.xml -- $(GO_COVER_ARGS)
	go tool cover -func=coverage.out

# gocover-cobertura 由统一 CI 镜像预装；-strict 让「包/模块信息缺失被静默跳过」直接失败。
.PHONY: cover-go-cobertura
cover-go-cobertura: cover-go ## Coveralls 的 golang parser 会把包前缀压成 basename，改用 Cobertura 保留完整 filename 路径
	@echo "[Coverage] coverage.out → coverage.xml（Cobertura）"
	gocover-cobertura -by-files -strict < coverage.out > coverage.xml

#####################
## 打包 相关
#####################

# 主程序名：与 .goreleaser.yaml 的归档前缀保持一致。
APP_NAME ?= release-cleaner-action

# ===== §3.4 版本变量块（原样复制，不要改）=====

# 版本信息（支持外部传入）：VERSION=v1.2.3 make goreleaser-release
# 注意：若本地存在形如 refs/tags/vX.Y.Z 的异常标签，git describe 会返回带路径前缀的
# 版本号（如 refs/tags/v0.0.32-...），此处统一剥离该前缀，避免污染版本号。
VERSION ?= $(shell v=$$(git describe --tags --always --dirty 2>/dev/null | sed 's|^refs/tags/||'); [ -n "$$v" ] && echo "$$v" || echo "dev")

# 构建时注入的版本名：流水线在 tag 创建前构建，用 GORELEASER_CURRENT_TAG 覆盖当前 tag；
# 本仓库的 tag 可能被 git describe 识别成 refs/tags/...，这里统一剥掉前缀。
GORELEASER_CURRENT_TAG = $(patsubst refs/tags/%,%,$(VERSION))

# RawVersion：去掉 tag 的 v 前缀，连字符原样保留。六种 tag 形态都在这里：
#   1.2.3 / 1.2.3-rc.1 / 1.2.3-beta.1 / 1.2.3-alpha.1 / 1.2.3-nightly.20260101 / 20260101123456
# 归档的文件名、二进制 buildinfo、校验文件都用它，不做任何替换。
GORELEASER_RAW_VERSION = $(shell printf '%s' '$(GORELEASER_CURRENT_TAG)' | sed -E 's/^[vV]//')

# ===== UPX 压缩（默认开启）=====
# GORELEASER_UPX_LINUX_ENABLED / GORELEASER_UPX_WINDOWS_ENABLED / GORELEASER_UPX_DARWIN_ENABLED 分别控制平台：
# linux / windows 默认开启，darwin 出于稳定与安全考虑默认关闭。
# GORELEASER_UPX_COMPRESS=auto|default|1|9|best（默认 auto）：auto 下 snapshot 目标与
# tag 含 -nightly. 的版本用 1（快），其余用 default（UPX 官方默认，省略 compress）；
# 显式赋值优先，snapshot 目标也不覆盖显式值。
GORELEASER_UPX_LINUX_ENABLED ?= true
GORELEASER_UPX_WINDOWS_ENABLED ?= true
GORELEASER_UPX_DARWIN_ENABLED ?= false
GORELEASER_UPX_COMPRESS ?= auto
GORELEASER_UPX_AUTO_LEVEL = $(if $(findstring -nightly.,$(GORELEASER_RAW_VERSION)),1,default)
GORELEASER_UPX_LEVEL = $(if $(filter auto,$(GORELEASER_UPX_COMPRESS)),$(GORELEASER_UPX_AUTO_LEVEL),$(GORELEASER_UPX_COMPRESS))
GORELEASER_UPX_WINDOWS_LEVEL = $(GORELEASER_UPX_LEVEL)
GORELEASER_UPX_DARWIN_LEVEL = $(GORELEASER_UPX_LEVEL)

# 传给 goreleaser 及其 before hook 的版本变量。
GORELEASER_ENV = GORELEASER_CURRENT_TAG='$(GORELEASER_CURRENT_TAG)' RAW_VERSION='$(GORELEASER_RAW_VERSION)' UPX_LINUX_ENABLED='$(GORELEASER_UPX_LINUX_ENABLED)' UPX_LEVEL='$(GORELEASER_UPX_LEVEL)' UPX_WINDOWS_ENABLED='$(GORELEASER_UPX_WINDOWS_ENABLED)' UPX_WINDOWS_LEVEL='$(GORELEASER_UPX_WINDOWS_LEVEL)' UPX_DARWIN_ENABLED='$(GORELEASER_UPX_DARWIN_ENABLED)' UPX_DARWIN_LEVEL='$(GORELEASER_UPX_DARWIN_LEVEL)'

# ===== 扩展点：注入参数 =====
# GORELEASER_EXTRA_ENV   以 KEY='value' 形式注入额外环境变量，同时作用于 goreleaser 与其 before hook。
# GORELEASER_EXTRA_ARGS  追加到 goreleaser 命令的 CLI 参数，如 --parallelism 4、额外 --skip。
GORELEASER_EXTRA_ENV ?=
GORELEASER_EXTRA_ARGS ?=

# ===== 打包目标 =====
# --skip=validate：tag 创建前构建需跳过 validate。归档就是产物，不能跳过 archive。

.PHONY: goreleaser-snapshot goreleaser-release

# 快照构建（无需 tag）
goreleaser-snapshot: GORELEASER_UPX_AUTO_LEVEL = 1
goreleaser-snapshot: ## 快照构建全平台归档（无需 tag）
	$(GORELEASER_ENV) $(GORELEASER_EXTRA_ENV) APP_NAME='$(APP_NAME)' goreleaser release --snapshot --clean --skip=validate $(GORELEASER_EXTRA_ARGS)

# 发布构建（CI 需传 GORELEASER_CURRENT_TAG 或 VERSION）
goreleaser-release: ## 发布构建全平台归档（可传 VERSION=<tag>）
	$(GORELEASER_ENV) $(GORELEASER_EXTRA_ENV) APP_NAME='$(APP_NAME)' goreleaser release --clean --skip=validate $(GORELEASER_EXTRA_ARGS)

#####################
## 同步 相关
#####################

# 同步 CI 模板脚本（缺失下载，sha256 不同则更新）
.PHONY: fetch-scripts
fetch-scripts:
	@echo "[Scripts] 同步 CI 模板脚本..."
	sh scripts/ci/fetch-scripts.sh --with skill

# 只更新 fetch-scripts.sh 自身（按 CI 平台自动选源）
.PHONY: update-fetch-scripts
update-fetch-scripts:
	@mkdir -p scripts/ci
	@platform=default; \
	if [ "$${GITHUB_ACTIONS:-}" = "true" ]; then \
		platform=github; \
	elif [ "$${CNB:-}" = "true" ]; then \
		platform=cnb; \
	fi; \
	case "$$platform" in \
		github) url='https://raw.githubusercontent.com/dtapps/ci-templates/main/scripts/ci/fetch-scripts.sh' ;; \
		*) url='https://cnb.cool/dtapp/ci-templates/-/git/raw/main/scripts/ci/fetch-scripts.sh' ;; \
	esac; \
	echo "[Scripts] 更新 fetch-scripts.sh 自身 (platform=$$platform, url=$$url)"; \
	curl -fsSL "$$url" -o scripts/ci/fetch-scripts.sh
