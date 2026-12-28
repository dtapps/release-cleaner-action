#!/usr/bin/env bash
# 发布单个 Skill 到 ClawHub：失败后按次数重试，超过上限即失败退出。
#
# 用法：publish-clawhub.sh <skill_dir> <slug> <name> <max_retries>
#   <max_retries> 是失败后的重试次数，会被钳到 0..10；非数字按 10 处理。
#   PUBLISH_RETRY_WAIT 控制每次重试前的等待秒数，默认 60。
#   tags 优先取 SKILL_TAGS（GitHub），否则按渠道推导：stable → latest，其他渠道用渠道名。
#   PUBLISH_CHANGELOG 可覆盖发布说明；未设置时按 CNB / GitHub 现有环境变量拼装。
set -euo pipefail

log() { printf '%s\n' "$*" >&2; }

if [ "$#" -ne 4 ]; then
  log "用法：${0##*/} <skill_dir> <slug> <name> <max_retries>"
  exit 2
fi
skill_dir="$1"
skill_slug="$2"
skill_name="$3"
max_retries="$4"

case "$max_retries" in
  '' | *[!0-9]*) max_retries=10 ;;
esac
[ "$max_retries" -le 10 ] || max_retries=10

version="${PUBLISH_VERSION:-${INTERIOR_VERSION_NUMBER:-${VERSION:-}}}"
[ -n "$version" ] || {
  log "错误：缺少版本号（PUBLISH_VERSION / INTERIOR_VERSION_NUMBER / VERSION）"
  exit 2
}
[ -f "$skill_dir/SKILL.md" ] || {
  log "错误：$skill_dir/SKILL.md 不存在"
  exit 2
}

if [ -n "${SKILL_TAGS:-}" ]; then
  skill_tags="$SKILL_TAGS"
else
  channel="${INTERIOR_CHANNEL:-${CHANNEL:-}}"
  if [ -z "$channel" ] || [ "$channel" = "stable" ]; then
    skill_tags="latest"
  else
    skill_tags="$channel"
  fi
fi

if [ -n "${PUBLISH_CHANGELOG:-}" ]; then
  changelog="$PUBLISH_CHANGELOG"
elif [ -n "${CNB_REPO_NAME:-}" ]; then
  changelog="${CNB_REPO_NAME} ${INTERIOR_VERSION:-}（${INTERIOR_VERSION_TYPE:-} · ${INTERIOR_CHANNEL:-}）"
else
  changelog="发布 ${TAG:-}（${VERSION_TYPE:-} / ${CHANNEL:-}，version=${VERSION:-}）"
fi

is_version_exists() {
  printf '%s\n' "$1" | grep -Eiq \
    -e '版本.*(已存在|已发布)' \
    -e '(已存在|已发布).*版本' \
    -e 'slug.*(已存在|冲突)' \
    -e '版本号.*(必须大于|不能小于|必须高于)' \
    -e 'version.*(already exists|exists|published|duplicate|must be greater|greater than|higher than|increment)' \
    -e '(already exists|duplicate|published).*version'
}

retry_wait="${PUBLISH_RETRY_WAIT:-60}"
attempt=0
while :; do
  if output="$(clawhub --no-input skill publish "$skill_dir" \
    --slug "$skill_slug" \
    --name "$skill_name" \
    --version "$version" \
    --tags "$skill_tags" \
    --changelog "$changelog" 2>&1)"; then
    [ -n "$output" ] && printf '%s\n' "$output" >&2
    log "发布成功：${skill_dir}"
    exit 0
  fi
  [ -n "$output" ] && printf '%s\n' "$output" >&2
  if is_version_exists "$output"; then
    log "跳过（版本 ${version} 已存在）：${skill_dir}"
    exit 0
  fi
  if [ "$attempt" -ge "$max_retries" ]; then
    log "发布失败：已重试 ${attempt} 次仍失败：${skill_dir}"
    exit 1
  fi
  attempt=$((attempt + 1))
  log "发布失败，等待 ${retry_wait} 秒后重试第 ${attempt}/${max_retries} 次：${skill_dir}"
  sleep "$retry_wait"
done
