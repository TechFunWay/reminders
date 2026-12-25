#!/bin/bash
# 全平台编译打包——产物格式对齐 brick-game 项目 release/<VERSION>/ 发行目录规范：
#   techfunway-reminders-<VERSION>-{linux,macos}-{amd64,arm64}.tar.gz
#   techfunway-reminders-<VERSION>-windows-amd64.zip
#   docker-compose.yml（镜像 tag 钉死为当前版本）/ docker-compose.latest.yml
#   CHANGELOG.md / screenshots/（截图只留本机，不打包不上传）
# 发行包必备文件清单见 AGENTS.md「打包与发行」一节，两个打包脚本共同保证。
#
# 压缩包内为 <包名>/ 目录：reminder 二进制 + static/dist 前端资源
# （启动示例：./reminder -web-dir ./static/dist -data-dir ./data）。
# reminders 使用 CGO（mattn/go-sqlite3），各平台编译方式：
#   linux        → golang:1.26-alpine 容器内 CGO_ENABLED=1 静态编译
#   darwin       → 本机 clang（amd64 目标加 -arch x86_64）
#   windows      → mingw-w64（x86_64-w64-mingw32-gcc，brew install mingw-w64）
set -e

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

# 把 zip 里的时间戳、权限、扩展字段等打包机元数据固定；中文文件名依赖 Python
# zipfile 自动写入的 UTF-8 标志位，Windows 资源管理器解压才不会乱码。
sanitize_zip_metadata() {
  local archive=$1
  python3 - "$archive" <<'PY'
import os
import sys
import zipfile

archive = sys.argv[1]
tmp = archive + ".sanitized"
with zipfile.ZipFile(archive, "r") as src, zipfile.ZipFile(tmp, "w", zipfile.ZIP_DEFLATED) as dst:
    dst.comment = b""
    for info in src.infolist():
        name = info.filename
        basename = name.rsplit("/", 1)[-1]
        if basename == ".DS_Store" or basename.startswith("._"):
            continue
        clean = zipfile.ZipInfo(name, date_time=(1980, 1, 1, 0, 0, 0))
        clean.compress_type = zipfile.ZIP_DEFLATED
        clean.create_system = 0
        clean.external_attr = 0x10 if info.is_dir() else 0x20
        clean.internal_attr = 0
        clean.extra = b""
        clean.comment = b""
        dst.writestr(clean, src.read(info))
os.replace(tmp, archive)
PY
}

APP_NAME="reminder"
PACKAGE_PREFIX="techfunway-reminders"
VERSION=$(cat VERSION | tr -d '\n')
BUILD_TIME=$(date +%Y-%m-%dT%H:%M:%S)
GIT_COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo "unknown")
LDFLAGS="-X smallgo/server/version.Version=${VERSION} -X smallgo/server/version.BuildTime=${BUILD_TIME} -X smallgo/server/version.GitCommit=${GIT_COMMIT} -X smallgo/server/version.AppName=提醒事项"

echo "Building frontend..."
if [ ! -d web/node_modules ]; then
  npm --prefix web ci
fi
npm --prefix web run build

echo "Copying frontend..."
rm -rf server/static/dist
mkdir -p server/static/dist
cp -R web/dist/. server/static/dist/

BUILD_DIR="release/${VERSION}"
rm -rf "${BUILD_DIR}"
mkdir -p "${BUILD_DIR}"

PLATFORMS=(
  "linux/amd64"
  "linux/arm64"
  "darwin/amd64"
  "darwin/arm64"
  "windows/amd64"
)

for PLATFORM in "${PLATFORMS[@]}"; do
  IFS="/" read -r GOOS GOARCH <<< "$PLATFORM"
  # 产物文件名里的系统名：Go 的 GOOS 叫 darwin，但用户只认 macos，
  # 产物一律写成 macos（2026-12-02 用户定调，全部应用统一）。
  LABEL="${GOOS/darwin/macos}"
  OUTPUT_NAME="${PACKAGE_PREFIX}-${VERSION}-${LABEL}-${GOARCH}"

  echo "Building ${OUTPUT_NAME}..."

  if [ "$GOOS" = "linux" ]; then
    # Linux 目标要 CGO（mattn/go-sqlite3），用本机 zig cc 交叉编译。
    # **不再用 Docker 编译 Go**（2026-12-06 用户定调）：Docker 只用于镜像构建；
    # 而且 Apple Silicon 上 docker 的 linux/amd64 是 QEMU 模拟，Go 编译器会在里面 SIGSEGV。
    ZIG="${ZIG:-$(command -v zig 2>/dev/null || true)}"
    if [ -z "$ZIG" ] || [ ! -x "$ZIG" ]; then
      echo "错误：未找到 zig（brew install zig，或设 ZIG=/path/to/zig）" >&2
      exit 1
    fi
    case "$GOARCH" in
      amd64) ZIG_TARGET="x86_64-linux-musl" ;;
      arm64) ZIG_TARGET="aarch64-linux-musl" ;;
      *) echo "错误：不支持的 Linux 架构：$GOARCH" >&2; exit 1 ;;
    esac
    (cd server && \
      CGO_ENABLED=1 \
      CC="$ZIG cc -target ${ZIG_TARGET}" \
      ZIG_GLOBAL_CACHE_DIR="${ROOT_DIR}/../tmp/tools/zig-cache" \
      ZIG_LOCAL_CACHE_DIR="${ROOT_DIR}/../tmp/tools/zig-cache-local" \
      GOOS=linux GOARCH=$GOARCH \
      go build -ldflags "${LDFLAGS} -extldflags -static" -o "${OUTPUT_NAME}" .)
  elif [ "$GOOS" = "windows" ]; then
    (cd server && \
      CGO_ENABLED=1 \
      CC=x86_64-w64-mingw32-gcc \
      GOOS=windows GOARCH=amd64 \
      go build -ldflags "${LDFLAGS} -extldflags -static" -o "../server/${OUTPUT_NAME}.exe" .)
  elif [ "$GOARCH" = "amd64" ]; then
    # Apple Silicon 上交叉编译 x86_64：给 clang 指定 -arch
    (cd server && \
      CGO_ENABLED=1 CC="clang -arch x86_64" \
      GOOS=darwin GOARCH=amd64 \
      go build -ldflags "${LDFLAGS}" -o "../server/${OUTPUT_NAME}" .)
  else
    (cd server && \
      CGO_ENABLED=1 \
      GOOS=$GOOS GOARCH=$GOARCH \
      go build -ldflags "${LDFLAGS}" -o "../server/${OUTPUT_NAME}" .)
  fi

  mkdir -p "${BUILD_DIR}/${OUTPUT_NAME}/static"
  if [ "$GOOS" = "windows" ]; then
    cp "server/${OUTPUT_NAME}.exe" "${BUILD_DIR}/${OUTPUT_NAME}/${APP_NAME}.exe"
    rm "server/${OUTPUT_NAME}.exe"
  else
    cp "server/${OUTPUT_NAME}" "${BUILD_DIR}/${OUTPUT_NAME}/${APP_NAME}"
    rm "server/${OUTPUT_NAME}"
  fi
  cp -R server/static/dist "${BUILD_DIR}/${OUTPUT_NAME}/static/dist"
  if [ "$GOOS" = "windows" ]; then
    cp scripts/windows/* "${BUILD_DIR}/${OUTPUT_NAME}/"
  else
    cp scripts/unix/*.sh "${BUILD_DIR}/${OUTPUT_NAME}/"
    chmod 755 "${BUILD_DIR}/${OUTPUT_NAME}"/*.sh
  fi

  find "${BUILD_DIR}/${OUTPUT_NAME}" -name '.DS_Store' -delete

  cd "${ROOT_DIR}/${BUILD_DIR}"
  if [ "$GOOS" = "windows" ]; then
    # 中文文件名（启动.bat / 停止.bat）必须带 UTF-8 标志位，否则 Windows
    # 资源管理器解压出来是乱码；Info-ZIP 的 zip 不置这个标志，改用 mkzip.py。
    python3 "$ROOT_DIR/scripts/mkzip.py" . "$OUTPUT_NAME"
    sanitize_zip_metadata "$OUTPUT_NAME.zip"
  else
    COPYFILE_DISABLE=1 tar czf "${OUTPUT_NAME}.tar.gz" "${OUTPUT_NAME}"
  fi
  cd "$ROOT_DIR"

  rm -rf "${BUILD_DIR}/${OUTPUT_NAME}"

  echo "Built ${OUTPUT_NAME}"
done

# 截图与更新日志随发行目录分发，版本目录自包含
# 商店图与界面截图只保留本机（2026-12-05 用户定调）：目录形式放好即可，
# 不打包成 zip、不上传发行版、不提交到任何仓库。
# README 引用的截图统一放 docs/screenshots/ 并入库（2026-12-05 用户定调）；
# 旧目录 images/screenshots/ 仅作回退。
SCREENSHOT_SRC="docs/screenshots"
[ -d "$SCREENSHOT_SRC" ] || SCREENSHOT_SRC="images/screenshots"
if [ -d "$SCREENSHOT_SRC" ]; then
  mkdir -p "${BUILD_DIR}/screenshots"
  cp "$SCREENSHOT_SRC"/* "${BUILD_DIR}/screenshots/"
  echo "Copied screenshots from ${SCREENSHOT_SRC} (本机留存，不打包不上传)"
fi
[ -f CHANGELOG.md ] && cp CHANGELOG.md "${BUILD_DIR}/CHANGELOG.md"

# 部署 compose 文件随发行产物分发；版本文件中的镜像 tag 替换为当前版本，
# 拷贝到目标主机后 docker compose up -d 即可运行；latest 文件原样分发。
sed "s|techfunways/reminders:latest|techfunways/reminders:${VERSION}|" deploy/docker-compose.yml > "${BUILD_DIR}/docker-compose.yml"
cp deploy/docker-compose.latest.yml "${BUILD_DIR}/docker-compose.latest.yml"
# 发行版附件里钉版本的 compose 用带版本号的文件名（docker-compose.v<版本>.yml），与 latest 一起上传。
cp "${BUILD_DIR}/docker-compose.yml" "${BUILD_DIR}/docker-compose.${VERSION}.yml"
echo "Copied docker-compose.yml and docker-compose.latest.yml"

# 目录说明：告诉用户每个文件是什么、哪个能装飞牛（2026-12-02 实测有用户
# 把 docker-multiarch.oci.tar 当飞牛安装包导入，报「格式错误」）。
if [ -f "${ROOT_DIR}/scripts/RELEASE-README.txt" ]; then
  cp "${ROOT_DIR}/scripts/RELEASE-README.txt" "${BUILD_DIR}/"
fi

echo "All builds completed in ${BUILD_DIR}/"
