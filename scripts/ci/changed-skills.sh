#!/usr/bin/env bash
# 找出本次发布需要重新发布的 Skill 目录：自上一个发布 Tag 以来没有任何文件变化的 Skill 直接跳过。
#
# 用法：
#   changed-skills.sh [--tag <tag>] [--base <ref>] [--all] [--space] [Skill 目录...]
#
# 不传目录时遍历 skills/*/SKILL.md 所在目录。
# stdout 只打印需要发布的目录（默认一行一个，--space 时空格分隔成一行），
# 诊断信息一律走 stderr，避免污染被重定向 / eval 的清单。
#
# 判定规则：
#   1. 基线：--base 指定的 ref；否则取 <tag> 父提交之前最近的 Tag；没有 --tag 时取 HEAD^ 之前最近的 Tag。
#   2. Skill 目录在 <基线>..HEAD 之间有任意文件差异，或基线里根本没有这个目录（新增）→ 需要发布。
#   3. 取不到基线（首次发布 / 历史不可用 / 基线正好是 HEAD）→ 全部发布，
#      宁可多发一次也不漏发。
#   4. CNB 默认浅克隆，基线解析失败时会尽力 `git fetch --unshallow --tags` 补全。
#
# 强制全部发布：--all 或 PUBLISH_ALL_SKILLS=true。
#
# 只比较提交之间的差异（git diff <基线> HEAD），不读工作区，
# 所以调用方必须在本轮 sync-skill-version.sh 改写 SKILL.md 之前执行。
set -euo pipefail

log() { printf '%s\n' "$*" >&2; }

usage() {
  printf '用法：%s [--tag <tag>] [--base <ref>] [--all] [--space] [Skill 目录...]\n' "${0##*/}" >&2
  printf '输出：需要发布的 Skill 目录清单（stdout），诊断信息走 stderr。\n' >&2
}

tag="${SKILL_TAG:-${TAG:-}}"
base=""
force_all=0
space=0
dirs=()

while [ "$#" -gt 0 ]; do
  case "$1" in
    --tag)
      if [ "$#" -lt 2 ]; then
        log "错误：--tag 需要一个参数"
        exit 2
      fi
      tag="$2"
      shift 2
      ;;
    --base)
      if [ "$#" -lt 2 ]; then
        log "错误：--base 需要一个参数"
        exit 2
      fi
      base="$2"
      shift 2
      ;;
    --all)
      force_all=1
      shift
      ;;
    --space)
      space=1
      shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    --)
      shift
      break
      ;;
    -*)
      log "错误：未知参数 $1"
      usage
      exit 2
      ;;
    *)
      dirs+=("$1")
      shift
      ;;
  esac
done

# `--` 之后的剩余参数也当作目录
while [ "$#" -gt 0 ]; do
  dirs+=("$1")
  shift
done

case "${PUBLISH_ALL_SKILLS:-}" in
  1 | true | TRUE | True | yes | YES) force_all=1 ;;
esac

if [ "${#dirs[@]}" -eq 0 ]; then
  shopt -s nullglob
  for skill_dir in skills/*; do
    [ -f "${skill_dir}/SKILL.md" ] || continue
    dirs+=("${skill_dir}")
  done
  shopt -u nullglob
fi

if [ "${#dirs[@]}" -eq 0 ]; then
  log "错误：没有找到任何带 SKILL.md 的 Skill 目录"
  exit 1
fi

emit_all() {
  if [ "$space" -eq 1 ]; then
    printf '%s\n' "${dirs[*]}"
  else
    printf '%s\n' "${dirs[@]}"
  fi
}

if [ "$force_all" -eq 1 ]; then
  log "已指定全部发布：${#dirs[@]} 个 Skill 全部参与本次发布"
  emit_all
  exit 0
fi

if ! command -v git >/dev/null 2>&1 || ! git rev-parse --git-dir >/dev/null 2>&1; then
  log "没有可用的 git 仓库，无法判断变更：全部发布"
  emit_all
  exit 0
fi

# 取 $1 之前最近的 Tag，并排除 $2（当前发布 Tag，避免把当前 Tag 当成基线）。
prev_tag_before() {
  local from="$1" exclude="${2:-}" out=""
  if [ -n "$exclude" ]; then
    out="$(git describe --tags --abbrev=0 --exclude "$exclude" "$from" 2>/dev/null || true)"
  else
    out="$(git describe --tags --abbrev=0 "$from" 2>/dev/null || true)"
  fi
  printf '%s' "$out"
}

base_sha=""

resolve_base() {
  local ref=""
  base_sha=""
  if [ -n "$base" ]; then
    ref="$base"
  elif [ -n "$tag" ] && git rev-parse -q --verify "refs/tags/${tag}^{commit}" >/dev/null 2>&1; then
    ref="$(prev_tag_before "refs/tags/${tag}^" "$tag")"
    if [ -z "$ref" ]; then
      log "Tag ${tag} 之前找不到更早的 Tag（首次发布或本地历史不全）"
      return 1
    fi
  else
    ref="$(prev_tag_before "HEAD^" "$tag")"
    if [ -z "$ref" ]; then
      ref="$(prev_tag_before "HEAD" "$tag")"
    fi
  fi
  [ -n "$ref" ] || return 1
  base_sha="$(git rev-parse -q --verify "${ref}^{commit}" 2>/dev/null || true)"
  [ -n "$base_sha" ] || return 1
  log "比较基线：${ref}（${base_sha:0:10}）"
  return 0
}

# 尽力补全历史与 Tag；失败只告警，后面按「全部发布」兜底。
fetch_history() {
  if [ "$(git rev-parse --is-shallow-repository 2>/dev/null || echo false)" = "true" ]; then
    log "当前是浅克隆，尝试补全历史与 Tag"
    git fetch --quiet --tags --unshallow origin >/dev/null 2>&1 \
      || git fetch --quiet --tags --depth=1000 origin >/dev/null 2>&1 \
      || log "补全历史失败，仅用本地已有信息"
  else
    log "尝试获取远端 Tag"
    git fetch --quiet --tags origin >/dev/null 2>&1 || log "获取 Tag 失败，仅用本地已有信息"
  fi
}

if ! resolve_base; then
  fetch_history
  if ! resolve_base; then
    log "无法确定基线（首次发布或 git 历史不可用）：全部发布"
    emit_all
    exit 0
  fi
fi

head_sha="$(git rev-parse HEAD)"
if [ "$base_sha" = "$head_sha" ]; then
  log "基线与 HEAD 是同一个提交（${base_sha:0:10}），无法判断变更：全部发布"
  emit_all
  exit 0
fi

changed=()
skipped=0

for skill_dir in "${dirs[@]}"; do
  skill_dir="${skill_dir%/}"
  # 基线里没有这个目录 → 新增 Skill
  if ! git cat-file -e "${base_sha}:${skill_dir}" >/dev/null 2>&1; then
    log "+ ${skill_dir}（基线中不存在，按新增处理）"
    changed+=("$skill_dir")
    continue
  fi
  # 目录下任意文件有差异就发；git diff 出错也按有变更处理，避免漏发
  if git diff --quiet "$base_sha" HEAD -- "$skill_dir" >/dev/null 2>&1; then
    log "- ${skill_dir}（无变更，跳过）"
    skipped=$((skipped + 1))
  else
    log "+ ${skill_dir}（有变更）"
    changed+=("$skill_dir")
  fi
done

if [ "${#changed[@]}" -eq 0 ]; then
  log "没有需要发布的 Skill（共检查 ${#dirs[@]} 个，全部跳过）"
  exit 0
fi

if [ "$space" -eq 1 ]; then
  printf '%s\n' "${changed[*]}"
else
  printf '%s\n' "${changed[@]}"
fi

log "本次发布 ${#changed[@]} 个 Skill，跳过 ${skipped} 个"
