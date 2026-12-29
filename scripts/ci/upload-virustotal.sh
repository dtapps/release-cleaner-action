#!/bin/sh
# 把 Release 产物提交给 VirusTotal 扫描：GitHub / CNB 共用。
#
# 用法：
#   sh scripts/ci/upload-virustotal.sh --platform github --tag v1.2.3
#   PLUGIN_DOWNLOAD_ICONS=github,virustotal sh scripts/ci/upload-virustotal.sh --platform cnb --tag v1.2.3
#   sh scripts/ci/upload-virustotal.sh --platform cnb --tag v1.2.3 --icons 'vscode,gitlab'
#
# 判定与跳过（退出码都是 0）：
#   1) --icons 或 PLUGIN_DOWNLOAD_ICONS 里没有 virustotal → 直接跳过，不占 API 配额；
#   2) 未配置 VIRUSTOTAL_API_KEY → 告警跳过，不影响已发布的 Release。
#
# 流程：
#   1) 先取该 tag 的 SHA256SUMS，以它列出的文件清单为准逐个下载 Release 附件，并按清单校验 sha256；
#   2) 用 sha256 查 VirusTotal：已有报告就只打印链接，不重复上传（省 API 配额）；
#   3) 没有报告的文件才上传（超过 32MB 先换一次性上传地址），免费 API 每分钟 4 次请求，相邻两次请求默认间隔 15 秒；
#   4) 单个文件失败只告警，最后汇总；有失败（含 SHA256SUMS 缺失）时退出 1。
#
# 环境变量：
#   VIRUSTOTAL_API_KEY    VirusTotal API Key（必需）
#   PLUGIN_DOWNLOAD_ICONS 仓库配置里的图标列（逗号 / 分号 / 竖线 / 空格分隔），含 virustotal 才上传
#   VT_API_BASE           API 基址，默认 https://www.virustotal.com/api/v3
#   VT_INTERVAL           相邻两次 API 请求的间隔秒数，默认 15（免费 API 每分钟 4 次）
#   VT_MAX_RETRIES        遇到 429 的重试次数，默认 3
#   VT_READY_RETRIES      等 Release 附件出现的重试次数，默认 20
#   VT_READY_INTERVAL     等 Release 附件出现的间隔秒数，默认 30
#   VT_WORK_DIR           附件下载目录，默认临时目录（结束时删除）
#   github：GH_TOKEN / GITHUB_REPOSITORY（gh CLI 直接读取），或 RELEASE_GITHUB_TOKEN / RELEASE_GITHUB_REPO
#   cnb   ：CNB_TOKEN / CNB_REPO_SLUG，或 RELEASE_CNB_TOKEN / RELEASE_CNB_REPO；
#           下载域名可用 RELEASE_CNB_WEB 覆盖（默认 https://cnb.cool）
#
# 依赖：curl、sha256sum（或 shasum / openssl）；github 平台还需要 gh。

set -u

usage() {
  sed -n '2,/^$/p' "$0" | sed 's/^# \{0,1\}//' | sed '/^$/d'
}

info() { printf '%s\n' "$*"; }
warn() { printf '⚠ %s\n' "$*" >&2; }
die() {
  printf '错误：%s\n' "$*" >&2
  exit 2
}

# 按顺序取第一个非空环境变量：pick_env 候选1 候选2 ...
pick_env() {
  for pe_name in "$@"; do
    eval "pe_value=\${$pe_name:-}"
    if [ -n "$pe_value" ]; then
      printf '%s' "$pe_value"
      return 0
    fi
  done
  return 0
}

PLATFORM=
TAG=
ICONS=
ICONS_SET=0

while [ $# -gt 0 ]; do
  case "$1" in
    --platform)
      PLATFORM=${2:-}
      shift
      [ $# -gt 0 ] && shift
      ;;
    --tag)
      TAG=${2:-}
      shift
      [ $# -gt 0 ] && shift
      ;;
    --icons)
      ICONS=${2:-}
      ICONS_SET=1
      shift
      [ $# -gt 0 ] && shift
      ;;
    -h | --help)
      usage
      exit 0
      ;;
    *)
      echo "未知参数：$1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

case "$PLATFORM" in
  github | cnb) ;;
  *)
    die "--platform 只能是 github / cnb（当前：${PLATFORM:-空}）"
    ;;
esac
[ -n "$TAG" ] || die "--tag 不能为空（例如 v1.2.3）"

# 命令行显式传 --icons（哪怕是空串）优先，否则读仓库配置注入的 PLUGIN_DOWNLOAD_ICONS
[ "$ICONS_SET" = '1' ] || ICONS=${PLUGIN_DOWNLOAD_ICONS:-}

if ! printf '%s' "$ICONS" | tr ',;| ' '\n\n\n\n' | tr 'A-Z' 'a-z' | grep -qx 'virustotal'; then
  info "图标列里没有 virustotal（当前：${ICONS:-空}），跳过 VirusTotal 上传"
  exit 0
fi

VT_KEY=${VIRUSTOTAL_API_KEY:-}
if [ -z "$VT_KEY" ]; then
  warn '未配置 VIRUSTOTAL_API_KEY，跳过 VirusTotal 上传'
  exit 0
fi

VT_API=${VT_API_BASE:-https://www.virustotal.com/api/v3}
VT_API=${VT_API%/}
VT_INTERVAL=${VT_INTERVAL:-15}
VT_MAX_RETRIES=${VT_MAX_RETRIES:-3}
VT_READY_RETRIES=${VT_READY_RETRIES:-20}
VT_READY_INTERVAL=${VT_READY_INTERVAL:-30}
for vt_num in "$VT_INTERVAL" "$VT_MAX_RETRIES" "$VT_READY_RETRIES" "$VT_READY_INTERVAL"; do
  case "$vt_num" in
    '' | *[!0-9]*) die "VT_INTERVAL / VT_MAX_RETRIES / VT_READY_RETRIES / VT_READY_INTERVAL 必须是数字（当前：${vt_num:-空}）" ;;
  esac
done

GH_REPO=$(pick_env RELEASE_GITHUB_REPO GITHUB_REPOSITORY)
GH_TOKEN=$(pick_env RELEASE_GITHUB_TOKEN GH_TOKEN)
CNB_REPO=$(pick_env RELEASE_CNB_REPO CNB_REPO_SLUG)
CNB_TOKEN=$(pick_env RELEASE_CNB_TOKEN CNB_TOKEN)
CNB_WEB=${RELEASE_CNB_WEB:-https://cnb.cool}
CNB_WEB=${CNB_WEB%/}

case "$PLATFORM" in
  github)
    [ -n "$GH_REPO" ] || die '缺少仓库（RELEASE_GITHUB_REPO / GITHUB_REPOSITORY）'
    command -v gh >/dev/null 2>&1 || die '缺少 gh CLI'
    # gh 从环境变量取默认仓库与令牌，解析出的值必须导出才生效
    export GH_REPO
    [ -n "$GH_TOKEN" ] && export GH_TOKEN
    ;;
  cnb)
    [ -n "$CNB_REPO" ] || die '缺少仓库（RELEASE_CNB_REPO / CNB_REPO_SLUG）'
    ;;
esac

DL_DIR=${VT_WORK_DIR:-}
OWN_DIR=0
if [ -z "$DL_DIR" ]; then
  DL_DIR=$(mktemp -d) || die '无法创建临时目录'
  OWN_DIR=1
else
  mkdir -p "$DL_DIR" || die "无法创建下载目录：$DL_DIR"
fi
BODY=$(mktemp) || die '无法创建临时文件'

cleanup() {
  rm -f "$BODY"
  [ "$OWN_DIR" = '1' ] && rm -rf "$DL_DIR"
}
trap cleanup EXIT HUP INT TERM

# 下载 Release 附件；文件名来自 SHA256SUMS，只接受平铺的普通文件名
# 失败时把 HTTP 状态码留在 DL_HTTP、命令输出留在 DL_ERR，方便上层打印真实原因
DL_HTTP=
DL_ERR=
dl_reason() {
  dl_text=
  [ -z "$DL_HTTP" ] || dl_text="HTTP ${DL_HTTP}"
  if [ -n "$DL_ERR" ]; then
    if [ -n "$dl_text" ]; then
      dl_text="${dl_text}：${DL_ERR}"
    else
      dl_text=$DL_ERR
    fi
  fi
  [ -n "$dl_text" ] || dl_text='未知原因'
  printf '%s' "$dl_text"
}
# CNB 附件下载：这个接口不接受 Authorization 头（带上会直接 400 Invalid argument），
# 所以先匿名取；只有匿名被拒（401/403）时才带令牌重试一次。结果写 DL_HTTP。
cnb_fetch() {
  cf_url=$1
  cf_out=$2
  DL_HTTP=$(curl -sSL --connect-timeout 10 --max-time 600 \
    -w '%{http_code}' -o "$cf_out" "$cf_url" </dev/null 2>/dev/null) || DL_HTTP=000
  case "$DL_HTTP" in
    401 | 403)
      [ -n "${CNB_TOKEN:-}" ] || return 0
      rm -f "$cf_out"
      DL_HTTP=$(curl -sSL --connect-timeout 10 --max-time 600 \
        -H "Authorization: Bearer ${CNB_TOKEN}" \
        -w '%{http_code}' -o "$cf_out" "$cf_url" </dev/null 2>/dev/null) || DL_HTTP=000
      ;;
  esac
  return 0
}
download_asset() {
  da_name=$1
  DL_HTTP=
  DL_ERR=
  case "$da_name" in
    */* | .*)
      warn "忽略异常文件名：$da_name"
      return 1
      ;;
  esac
  case "$PLATFORM" in
    github)
      DL_ERR=$(gh release download "$TAG" --pattern "$da_name" --dir "$DL_DIR" --clobber </dev/null 2>&1 >/dev/null) \
        || return 1
      ;;
    cnb)
      cnb_fetch "$CNB_WEB/$CNB_REPO/-/releases/download/$TAG/$da_name" "$DL_DIR/$da_name"
      case "$DL_HTTP" in
        200) ;;
        *)
          # 失败时服务端会把原因写在响应体里（如 release for tag v1.2.6 not found），带出来便于定位
          if [ -s "$DL_DIR/$da_name" ]; then
            DL_ERR=$(tr -d '\0' <"$DL_DIR/$da_name" 2>/dev/null | head -c 300 | tr -d '\r\n')
          fi
          rm -f "$DL_DIR/$da_name"
          return 1
          ;;
      esac
      ;;
  esac
  [ -s "$DL_DIR/$da_name" ]
}

sha256_of() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" 2>/dev/null | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" 2>/dev/null | awk '{print $1}'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "$1" 2>/dev/null | awk '{print $NF}'
  else
    return 1
  fi
}

# 免费 API 每分钟只有 4 次请求：除第一次外，每次请求前都先等一个间隔
VT_REQUESTS=0
vt_throttle() {
  [ "$VT_REQUESTS" -eq 0 ] || sleep "$VT_INTERVAL"
  VT_REQUESTS=$((VT_REQUESTS + 1))
}

# 按 sha256 查询是否已有报告，结果写 VT_STATE：found / missing / rate / error:<状态码>
# 不用 $(...) 取结果：子 shell 里的赋值会丢，节流计数也会跟着丢。
VT_STATE=
vt_lookup() {
  vl_hash=$1
  vt_throttle
  vl_attempt=0
  while :; do
    vl_code=$(curl -sS -o "$BODY" -w '%{http_code}' --connect-timeout 10 --max-time 60 \
      -H "x-apikey: $VT_KEY" "$VT_API/files/$vl_hash" </dev/null 2>/dev/null) || vl_code=000
    case "$vl_code" in
      200)
        VT_STATE=found
        return 0
        ;;
      404)
        VT_STATE=missing
        return 0
        ;;
      429)
        vl_attempt=$((vl_attempt + 1))
        if [ "$vl_attempt" -gt "$VT_MAX_RETRIES" ]; then
          VT_STATE=rate
          return 0
        fi
        warn "VirusTotal 查询被限流，${VT_INTERVAL} 秒后重试（${vl_attempt}/${VT_MAX_RETRIES}）"
        sleep "$VT_INTERVAL"
        ;;
      *)
        VT_STATE="error:$vl_code"
        return 0
        ;;
    esac
  done
}

# 超过 32MB 的文件不能走 files 接口，需要先换一次性上传地址
vt_upload_url() {
  vu_code=$(curl -sS -o "$BODY" -w '%{http_code}' --connect-timeout 10 --max-time 60 \
    -H "x-apikey: $VT_KEY" "$VT_API/files/upload_url" </dev/null 2>/dev/null) || vu_code=000
  [ "$vu_code" = '200' ] || return 1
  sed -n 's/.*"data"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$BODY" | head -n 1
}

# 上传单个文件，结果写 VT_RESULT：ok / rate / error:<状态码>
VT_RESULT=
vt_upload() {
  vup_path=$1
  vup_size=$(wc -c <"$vup_path" | tr -d ' ')
  vup_url="$VT_API/files"
  if [ "${vup_size:-0}" -ge 33554432 ]; then
    vup_url=$(vt_upload_url || true)
    if [ -z "$vup_url" ]; then
      VT_RESULT='error:upload_url'
      return 0
    fi
  fi
  vt_throttle
  vup_attempt=0
  while :; do
    vup_code=$(curl -sS -o "$BODY" -w '%{http_code}' --connect-timeout 10 --max-time 1800 \
      -H "x-apikey: $VT_KEY" -F "file=@$vup_path" "$vup_url" </dev/null 2>/dev/null) || vup_code=000
    case "$vup_code" in
      200 | 201)
        VT_RESULT=ok
        return 0
        ;;
      429)
        vup_attempt=$((vup_attempt + 1))
        if [ "$vup_attempt" -gt "$VT_MAX_RETRIES" ]; then
          VT_RESULT=rate
          return 0
        fi
        warn "VirusTotal 上传被限流，${VT_INTERVAL} 秒后重试（${vup_attempt}/${VT_MAX_RETRIES}）"
        sleep "$VT_INTERVAL"
        ;;
      *)
        VT_RESULT="error:$vup_code"
        return 0
        ;;
    esac
  done
}

SUMS_FILE='SHA256SUMS'

info "开始上传 ${TAG} 的 Release 产物到 VirusTotal（平台：${PLATFORM}）"
# 发版流水线里 Release 附件是在发布 Release 之后才上传的，VT 流水线可能先被触发，
# 所以先等 SHA256SUMS 出现；401/403 是鉴权问题，等也不会变好，直接失败。
vt_ready_attempt=0
while :; do
  download_asset "$SUMS_FILE" && break
  vt_ready_attempt=$((vt_ready_attempt + 1))
  case "$DL_HTTP" in
    400 | 401 | 403)
      warn "下载 ${SUMS_FILE} 被拒绝（$(dl_reason)），先确认版本号与令牌权限"
      exit 1
      ;;
  esac
  if [ "$vt_ready_attempt" -ge "$VT_READY_RETRIES" ]; then
    warn "等待 ${VT_READY_RETRIES} 次仍取不到 ${SUMS_FILE}（tag：${TAG}，$(dl_reason)），无法确认要上传的文件清单"
    exit 1
  fi
  warn "Release 附件还没就绪（${SUMS_FILE}，$(dl_reason)），${VT_READY_INTERVAL} 秒后重试（${vt_ready_attempt}/${VT_READY_RETRIES}）"
  sleep "$VT_READY_INTERVAL"
done

TOTAL=0
PRESENT=0
UPLOADED=0
FAILED=0

while IFS= read -r vt_line || [ -n "$vt_line" ]; do
  vt_line=$(printf '%s' "$vt_line" | tr -d '\r')
  [ -n "$vt_line" ] || continue
  vt_hash=$(printf '%s' "$vt_line" | awk '{print $1}' | tr 'A-F' 'a-f')
  vt_name=$(printf '%s' "$vt_line" | sed -e 's/^[^[:space:]]*[[:space:]]*[*]\{0,1\}//')
  case "$vt_hash" in
    *[!0-9a-f]*)
      warn "跳过无法识别的 ${SUMS_FILE} 行：$vt_line"
      continue
      ;;
  esac
  if [ "${#vt_hash}" -ne 64 ] || [ -z "$vt_name" ]; then
    warn "跳过无法识别的 ${SUMS_FILE} 行：$vt_line"
    continue
  fi

  TOTAL=$((TOTAL + 1))
  if ! download_asset "$vt_name"; then
    warn "下载失败，跳过上传：${vt_name}（$(dl_reason)）"
    FAILED=$((FAILED + 1))
    continue
  fi
  # 清单里的哈希是唯一可信来源；本地能算就顺手校验一次，防止半截文件被传上去
  vt_local=$(sha256_of "$DL_DIR/$vt_name" || true)
  if [ -n "$vt_local" ] && [ "$vt_local" != "$vt_hash" ]; then
    warn "sha256 与 ${SUMS_FILE} 不一致，跳过上传：${vt_name}（本地 ${vt_local}）"
    FAILED=$((FAILED + 1))
    continue
  fi

  vt_lookup "$vt_hash"
  case "$VT_STATE" in
    found)
      PRESENT=$((PRESENT + 1))
      info "已有报告，跳过上传：${vt_name}（https://www.virustotal.com/gui/file/${vt_hash}）"
      continue
      ;;
    missing) ;;
    rate)
      warn "查询限流次数用尽，跳过：$vt_name"
      FAILED=$((FAILED + 1))
      continue
      ;;
    *)
      warn "查询 VirusTotal 失败（${VT_STATE#error:}），跳过：$vt_name"
      FAILED=$((FAILED + 1))
      continue
      ;;
  esac

  vt_upload "$DL_DIR/$vt_name"
  case "$VT_RESULT" in
    ok)
      UPLOADED=$((UPLOADED + 1))
      info "已提交扫描：${vt_name}（https://www.virustotal.com/gui/file/${vt_hash}）"
      ;;
    rate)
      warn "上传限流次数用尽：$vt_name"
      FAILED=$((FAILED + 1))
      ;;
    *)
      warn "上传失败（${VT_RESULT#error:}）：$vt_name"
      FAILED=$((FAILED + 1))
      ;;
  esac
done <"$DL_DIR/$SUMS_FILE"

info "VirusTotal 处理完成：共 ${TOTAL} 个文件，已有报告 ${PRESENT} 个，新上传 ${UPLOADED} 个，失败 ${FAILED} 个"
if [ "$TOTAL" -eq 0 ]; then
  warn "${SUMS_FILE} 里没有可上传的文件"
  exit 1
fi
[ "$FAILED" -eq 0 ] || exit 1
exit 0
