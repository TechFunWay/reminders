#!/bin/bash
# ---- 飞牛打包签名（统一口径，源自父仓库 fnos-signing/README.md）----
# 有开发者证书 -> 签名打包；无证书 -> --nosign 打调试包(不能上架)；旧版 fnpack 无 cert 子命令 -> 原样构建。
fnpack_build() {
  if ! fnpack cert --help >/dev/null 2>&1; then
    fnpack build
    return
  fi
  if fnpack cert status 2>&1 | grep -qi 'not configured'; then
    echo "⚠️  本机未导入飞牛开发者证书，改用 --nosign 打调试包（此包不能提交上架）" >&2
    fnpack build --nosign
  else
    fnpack build
  fi
}

set -e

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"
# fnos-osmin-gate：飞牛统一网关强制要求 os_min_version ≥ 1.1.3100（2026-12-21 审核驳回，防再犯）
python3 - <<'FNOSOSMINGATE'
import re, sys
m = re.search(r'^os_min_version\s*=\s*(\S+)', open('fnpack/manifest', encoding='utf-8').read(), re.M)
v = m.group(1) if m else ''
try:
    ok = tuple(int(x) for x in v.split('.')) >= (1, 1, 3100)
except ValueError:
    ok = False
if not ok:
    sys.exit('错误：os_min_version=%s 低于统一网关要求的 1.1.3100，飞牛上架会被审核驳回' % (v or '缺失'))
FNOSOSMINGATE

APP_NAME=$(python3 -c "import json; print(json.load(open('app.json'))['appname'])")
APP_DISPLAY_NAME=$(python3 -c "import json; print(json.load(open('app.json'))['display_name'])")
FNOS_PKG_NAME=$(awk -F'=' '/^appname/ {gsub(/^[ \t]+|[ \t]+$/, "", $2); print $2}' fnpack/manifest)
VERSION=$(cat VERSION | tr -d '\n')
BUILD_TIME=$(date +%Y-%m-%dT%H:%M:%S)
GIT_COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")
LDFLAGS="-X smallgo/server/version.Version=${VERSION} -X smallgo/server/version.BuildTime=${BUILD_TIME} -X smallgo/server/version.GitCommit=${GIT_COMMIT} -X smallgo/server/version.AppName=${APP_DISPLAY_NAME}"

# 桌面可见入口必须和彩彩助手（lottery）一致，留在飞牛统一网关域：
# protocol="" + gatewayPrefix + gatewaySocket + url=/app/<包名>。这样应用页面
# 无论从桌面图标、飞牛手机 App 还是远程域名打开，都跑在网关域上，飞牛会话就在
# 本域，登录票据（POST api/auth/fnos/ticket）当场就能签发，不需要任何跳转。
# 反面教材是 v0.3.12 把主入口改成「应用自己的直连服务端口」+ v0.3.15/16 围绕它
# 加的一堆跳转补丁：直连端口签不到票，只能整页跳到网关域取票，而飞牛 App 的
# 内嵌网页视图会拦下这次跨端口导航——用户看到的就是「点了飞牛登录又回到登录页」。
# 网关域里的隐藏入口 FnOSLogin 仍然保留：直连端口（局域网直连、旧书签）上的
# 访问者靠它做登录跳板（见 AGENTS.md「fnOS authorization」）。
python3 - <<'PY'
import json

with open("fnpack/app/ui/config", encoding="utf-8") as source:
    config = json.load(source)
entries = config[".url"]
main = entries.get("techfunway-reminders.main")
login = entries.get("techfunway-reminders.FnOSLogin")
if not main or main.get("type") != "url":
    raise SystemExit("fnOS desktop entry must use type=url")
if main.get("protocol") != "" or main.get("gatewayPrefix") != "/app/techfunway-reminders" or main.get("gatewaySocket") != "app.sock":
    raise SystemExit("fnOS main entry must stay on the unified gateway (protocol=\"\" + gatewayPrefix + gatewaySocket)")
if main.get("url") != "/app/techfunway-reminders":
    raise SystemExit("fnOS main entry must open /app/techfunway-reminders")
if "port" in main:
    raise SystemExit("fnOS main entry must not point at the app's own TCP port (the fnOS App blocks that jump)")
if not login or login.get("gatewayPrefix") != "/app/techfunway-reminders" or login.get("gatewaySocket") != "app.sock":
    raise SystemExit("fnOS hidden entry must use the reminders unified gateway")
if not login.get("noDisplay") or login.get("url") != "/app/techfunway-reminders/fnos-entry.html":
    raise SystemExit("fnOS hidden entry must point to the login trampoline and stay hidden")
PY

# Verify Docker is available (required for CGO cross-compilation)
if ! command -v docker &>/dev/null; then
  echo "Error: Docker is required for fnOS package builds (CGO cross-compilation)."
  echo "Install Docker Desktop and try again."
  exit 1
fi

echo "Building direct frontend..."
VITE_FNOS_APP=false VITE_BASE_PATH="/" npm --prefix web run build
rm -rf tmp/fnpack-www tmp/fnpack-ui
mkdir -p tmp/fnpack-www tmp/fnpack-ui
cp -R web/dist/. tmp/fnpack-www/
rm -rf server/static/dist
cp -R web/dist server/static/dist

echo "Building gateway frontend..."
VITE_FNOS_APP=true VITE_BASE_PATH="/app/${FNOS_PKG_NAME}/" npm --prefix web run build
cp -R web/dist/. tmp/fnpack-ui/

BUILD_DIR="release/${VERSION}"
mkdir -p ${BUILD_DIR}

# Save original manifest
cp fnpack/manifest fnpack/manifest.bak

for ARCH in "amd64" "arm64"; do
  FILE_ARCH="$ARCH"
  if [ "$ARCH" = "amd64" ]; then FILE_ARCH="x86"; fi
  echo "Building fnOS package for ${ARCH}..."

  # CGO（mattn/go-sqlite3）需要目标平台的 C 工具链，用本机 zig cc 交叉编译。
  # **不再用 Docker 编译 Go**（2026-12-06 用户定调）：Docker 只用于镜像构建；
  # 而且 Apple Silicon 上 docker 的 linux/amd64 是 QEMU 模拟，Go 编译器会在里面 SIGSEGV。
  ZIG="${ZIG:-$(command -v zig 2>/dev/null || true)}"
  if [ -z "$ZIG" ] || [ ! -x "$ZIG" ]; then
    echo "错误：未找到 zig（brew install zig，或设 ZIG=/path/to/zig）" >&2
    exit 1
  fi
  case "$ARCH" in
    amd64) ZIG_TARGET="x86_64-linux-musl" ;;
    arm64) ZIG_TARGET="aarch64-linux-musl" ;;
    *) echo "错误：不支持的 Linux 架构：$ARCH" >&2; exit 1 ;;
  esac
  echo "  Compiling Go binary with zig cc (CGO_ENABLED=1, linux/${ARCH}, target ${ZIG_TARGET})..."
  (cd server && \
    CGO_ENABLED=1 \
    CC="$ZIG cc -target ${ZIG_TARGET}" \
    ZIG_GLOBAL_CACHE_DIR="${ROOT_DIR}/../tmp/tools/zig-cache" \
    ZIG_LOCAL_CACHE_DIR="${ROOT_DIR}/../tmp/tools/zig-cache-local" \
    GOOS=linux GOARCH=${ARCH} \
    go build -ldflags "${LDFLAGS} -extldflags -static" -o "reminder-linux-${ARCH}" .)

  # Prepare build directory
  BUILD_PACK="${BUILD_DIR}/${APP_NAME}_${ARCH}"
  rm -rf "${BUILD_PACK}"
  mkdir -p "${BUILD_PACK}"

  # Copy fnpack template (only essential directories)
  cp -r fnpack/cmd "${BUILD_PACK}/"
  cp -r fnpack/config "${BUILD_PACK}/"
  cp -r fnpack/wizard "${BUILD_PACK}/"
  mkdir -p "${BUILD_PACK}/app"
  cp -r fnpack/app/ui "${BUILD_PACK}/app/"
  cp fnpack/ICON.PNG "${BUILD_PACK}/"
  cp fnpack/ICON_256.PNG "${BUILD_PACK}/"

  # Copy binary
  cp server/reminder-linux-${ARCH} "${BUILD_PACK}/app/reminder"
  chmod +x "${BUILD_PACK}/app/reminder"
  rm server/reminder-linux-${ARCH}

  # 飞牛包同时携带直连版 www/ 与网关版 ui/。
  mkdir -p "${BUILD_PACK}/app/www"
  cp -r tmp/fnpack-www/. "${BUILD_PACK}/app/www/"
  cp -r tmp/fnpack-ui/. "${BUILD_PACK}/app/ui/"

  # Generate manifest with correct platform
  if [ "$ARCH" = "amd64" ]; then
    FNOS_PLATFORM="x86"
  else
    FNOS_PLATFORM="arm"
  fi
  sed "s/^platform.*/platform              = ${FNOS_PLATFORM}/" fnpack/manifest > "${BUILD_PACK}/manifest"

  # Update version in manifest
  sed -i '' "s/^version.*/version               = ${VERSION#v}/" "${BUILD_PACK}/manifest" 2>/dev/null || \
  sed -i "s/^version.*/version               = ${VERSION#v}/" "${BUILD_PACK}/manifest"

  # Strip macOS metadata so it never ships inside the package
  find "${BUILD_PACK}" -name '.DS_Store' -delete

  # Build with fnpack
  cd "${BUILD_PACK}"
  fnpack_build
  cd "$ROOT_DIR"

  # Move the built fpk to release directory（文件名带版本号）
  if [ -f "${BUILD_PACK}/${FNOS_PKG_NAME}.fpk" ]; then
    mv "${BUILD_PACK}/${FNOS_PKG_NAME}.fpk" "${BUILD_DIR}/${FNOS_PKG_NAME}_${VERSION}_${FILE_ARCH}.fpk"
  elif [ -f "${BUILD_PACK}/../${FNOS_PKG_NAME}.fpk" ]; then
    mv "${BUILD_PACK}/../${FNOS_PKG_NAME}.fpk" "${BUILD_DIR}/${FNOS_PKG_NAME}_${VERSION}_${FILE_ARCH}.fpk"
  fi

  # Clean up
  rm -rf "${BUILD_PACK}"

  echo "Built ${FNOS_PKG_NAME}_${VERSION}_${FILE_ARCH}.fpk"
done

# Restore original manifest
mv fnpack/manifest.bak fnpack/manifest

# 截图、更新日志与部署 compose 随发行目录分发（与 build-all.sh 保持一致，
# 独立执行 fnpack 打包时也补齐发行目录必备文件，清单见 AGENTS.md「打包与发行」）
# README 引用的截图统一放 docs/screenshots/ 并入库；商店图与截图只留本机，
# 不打包 zip、不上传发行版。
SCREENSHOT_SRC="docs/screenshots"
[ -d "$SCREENSHOT_SRC" ] || SCREENSHOT_SRC="images/screenshots"
if [ -d "$SCREENSHOT_SRC" ]; then
  mkdir -p "${BUILD_DIR}/screenshots"
  cp "$SCREENSHOT_SRC"/* "${BUILD_DIR}/screenshots/"
fi
[ -f CHANGELOG.md ] && cp CHANGELOG.md "${BUILD_DIR}/CHANGELOG.md"
sed "s|techfunways/reminders:latest|techfunways/reminders:${VERSION}|" deploy/docker-compose.yml > "${BUILD_DIR}/docker-compose.yml"
cp deploy/docker-compose.latest.yml "${BUILD_DIR}/docker-compose.latest.yml"
# 发行版附件里钉版本的 compose 用带版本号的文件名（docker-compose.v<版本>.yml），与 latest 一起上传。
cp "${BUILD_DIR}/docker-compose.yml" "${BUILD_DIR}/docker-compose.${VERSION}.yml"

# fnpack 构建用的是网关前缀版前端（VITE_BASE_PATH=/app/<包名>/），打完后恢复
# 标准构建，避免开发服务器（make dev 直连端口模式）的静态资源被替换成前缀版。
echo "Restoring standard frontend build..."
npm --prefix web run build
rm -rf server/static/dist
mkdir -p server/static/dist
cp -R web/dist/. server/static/dist/

echo "fnOS packages completed in ${BUILD_DIR}/"
