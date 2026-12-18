#!/usr/bin/env bash
# 按当前平台从 GitHub Release 附件下载 release-cleaner-action CLI 并解压。
# 可执行文件路径写入 $GITHUB_ENV 的 RELEASE_CLEANER_BIN，供 run.sh 使用。
set -euo pipefail

REPO="dtapps/release-cleaner-action"
API="${GITHUB_API_URL:-https://api.github.com}"
SERVER="${GITHUB_SERVER_URL:-https://github.com}"
VERSION="${CLI_VERSION:-latest}"
TOKEN="${GH_TOKEN:-${GITHUB_TOKEN:-}}"
RUNNER_TEMP="${RUNNER_TEMP:-/tmp}"

# 1. 解析版本：latest 取最新正式版 tag，其余按传入的 tag 原样使用（如 v1.2.3）。
if [ "$VERSION" = "latest" ]; then
  api_args=(-fsSL -H "Accept: application/vnd.github+json")
  if [ -n "$TOKEN" ]; then
    api_args+=(-H "Authorization: Bearer $TOKEN")
  fi
  body="$(curl "${api_args[@]}" "$API/repos/$REPO/releases/latest")"
  tag="$(printf '%s' "$body" | sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
  if [ -z "$tag" ]; then
    echo "无法从 $API/repos/$REPO/releases/latest 解析 tag_name" >&2
    exit 1
  fi
else
  tag="$VERSION"
fi

# 2. 归档文件名里的版本是去掉 v 前缀的 RawVersion（连字符保留）。
raw="${tag#[vV]}"

# 3. 平台映射，与 .goreleaser.yaml 的 goos / goarch 保持一致。
case "$(uname -s)" in
  Linux*) os="linux" ;;
  Darwin*) os="darwin" ;;
  MINGW* | MSYS* | CYGWIN*) os="windows" ;;
  *)
    echo "不支持的系统：$(uname -s)" >&2
    exit 1
    ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) arch="amd64" ;;
  arm64 | aarch64) arch="arm64" ;;
  i386 | i686) arch="386" ;;
  *)
    echo "不支持的架构：$(uname -m)" >&2
    exit 1
    ;;
esac

case "$os" in
  linux) ext="tar.gz" ;;
  *) ext="zip" ;;
esac

# 4. 下载并解压到 RUNNER_TEMP，避免污染工作区。
asset="release-cleaner-action-$raw-$os-$arch.$ext"
url="$SERVER/$REPO/releases/download/$tag/$asset"
bin_dir="$RUNNER_TEMP/release-cleaner-action/$tag"
mkdir -p "$bin_dir"

echo "下载 $url"
if ! curl -fsSL --retry 3 --retry-delay 2 -o "$bin_dir/$asset" "$url"; then
  echo "下载失败：$url（确认该版本已发布，且包含 $os-$arch 归档）" >&2
  exit 1
fi

case "$ext" in
  tar.gz) tar -xzf "$bin_dir/$asset" -C "$bin_dir" ;;
  zip)
    # Windows runner 自带 bsdtar，可直接解 zip；类 Unix 优先用 unzip。
    if command -v unzip >/dev/null 2>&1; then
      unzip -oq "$bin_dir/$asset" -d "$bin_dir"
    else
      tar -xf "$bin_dir/$asset" -C "$bin_dir"
    fi
    ;;
esac

bin="$bin_dir/release-cleaner-action"
if [ "$os" = "windows" ]; then
  bin="$bin.exe"
fi
if [ ! -f "$bin" ]; then
  echo "解压后未找到可执行文件：$bin" >&2
  exit 1
fi
chmod +x "$bin"

# 5. 把路径交给后续的 run.sh。
if [ -n "${GITHUB_ENV:-}" ]; then
  echo "RELEASE_CLEANER_BIN=$bin" >>"$GITHUB_ENV"
fi
echo "CLI 就绪：$bin"
