#!/usr/bin/env bash
# 同步 skills/*/SKILL.md 的 frontmatter version 字段，统一写成 version: 'x.y.z'。
#
# 用法：
#   sync-skill-version.sh [--check] <version> [文件或目录...]
#
# 参数可以是 SKILL.md 文件，也可以是包含 SKILL.md 的目录（目录自动补 /SKILL.md），
# 两者可混用；不传时遍历 skills/*/SKILL.md。--check 只检查不修改，存在不一致时退出码 1。
# 只改 frontmatter（首行 --- 到下一个 ---）里的 version 行，正文不动。
set -euo pipefail

check_only=0
if [ "${1:-}" = "--check" ]; then
  check_only=1
  shift
fi

version="${1:-}"
if [ -z "$version" ]; then
  echo "用法：$0 [--check] <version> [skill 目录...]" >&2
  exit 2
fi
if ! printf '%s' "$version" | grep -qE '^[0-9A-Za-z._+-]+$'; then
  echo "错误：版本号只能包含字母、数字、点、下划线、加号、连字符：$version" >&2
  exit 2
fi
shift

if [ "$#" -gt 0 ]; then
  files=()
  for target in "$@"; do
    # 目录补 /SKILL.md；文件（或其它非目录路径）原样使用，便于直接传具体文件。
    if [ -d "$target" ]; then
      files+=("${target%/}/SKILL.md")
    else
      files+=("$target")
    fi
  done
else
  shopt -s nullglob
  files=(skills/*/SKILL.md)
  shopt -u nullglob
fi

if [ "${#files[@]}" -eq 0 ]; then
  echo "错误：没有找到任何 SKILL.md" >&2
  exit 1
fi

quote="$(printf '\047')"
checked=0
changed=0
mismatch=0

for file in "${files[@]}"; do
  if [ ! -f "$file" ]; then
    echo "错误：找不到 $file" >&2
    exit 1
  fi
  checked=$((checked + 1))

  if [ "$(head -n 1 "$file")" != "---" ]; then
    echo "错误：$file 缺少 frontmatter（首行不是 ---）" >&2
    exit 1
  fi

  fm_end="$(awk 'NR > 1 && $0 == "---" { print NR; exit }' "$file")"
  if [ -z "$fm_end" ]; then
    echo "错误：$file 的 frontmatter 缺少结束符 ---" >&2
    exit 1
  fi

  count="$(awk -v end="$fm_end" 'NR <= end && /^version:/ { c++ } END { print c + 0 }' "$file")"
  if [ "$count" -ne 1 ]; then
    echo "错误：$file 的 frontmatter 必须且只能包含一个 version 字段（实际 ${count} 个）" >&2
    exit 1
  fi

  old_raw="$(awk -v end="$fm_end" 'NR <= end && /^version:/ { sub(/^version:[[:space:]]*/, ""); print; exit }' "$file")"
  old="$(printf '%s' "$old_raw" | sed -E 's/^["'\'']//; s/["'\'']$//')"

  if [ "$old" = "$version" ]; then
    echo "= $file 已是 version: ${quote}${version}${quote}"
    continue
  fi

  if [ "$check_only" -eq 1 ]; then
    echo "! $file 当前为 ${quote}${old}${quote}，期望 ${quote}${version}${quote}"
    mismatch=$((mismatch + 1))
    continue
  fi

  awk -v end="$fm_end" -v v="$version" -v q="$quote" '
    NR <= end && /^version:/ && !done { print "version: " q v q; done = 1; next }
    { print }
  ' "$file" >"${file}.sync-tmp"
  mv "${file}.sync-tmp" "$file"

  new_raw="$(awk -v end="$fm_end" 'NR <= end && /^version:/ { sub(/^version:[[:space:]]*/, ""); print; exit }' "$file")"
  if [ "$new_raw" != "${quote}${version}${quote}" ]; then
    echo "错误：$file 同步 version 失败（当前：${new_raw}）" >&2
    exit 1
  fi
  echo "~ $file ${quote}${old}${quote} -> version: ${quote}${version}${quote}"
  changed=$((changed + 1))
done

if [ "$check_only" -eq 1 ]; then
  if [ "$mismatch" -gt 0 ]; then
    echo "检查未通过：${mismatch} 个文件不是 ${quote}${version}${quote}（共 ${checked} 个）" >&2
    exit 1
  fi
  echo "检查通过：${checked} 个文件均为 version: ${quote}${version}${quote}"
  exit 0
fi

echo "完成：检查 ${checked} 个文件，修改 ${changed} 个，目标版本 ${quote}${version}${quote}"
