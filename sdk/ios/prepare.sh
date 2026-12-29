#!/usr/bin/env bash
# 构建 OauthGoCore.xcframework 并复制到本目录（Package.swift 的 binaryTarget 指向它）
# 用法：在 macOS 上 ./prepare.sh （需 JDK 17+）
set -euo pipefail
cd "$(dirname "$0")/../core"
gradle assembleXCFramework
SRC="$(find "$(pwd)/build" -maxdepth 5 -type d -name 'OauthGoCore.xcframework' | head -n 1)"
if [ -z "$SRC" ]; then echo "未找到 OauthGoCore.xcframework（framework 链接仅在 macOS 上执行）" >&2; exit 1; fi
DEST="$(dirname "$0")/OauthGoCore.xcframework"
rm -rf "$DEST"
cp -R "$SRC" "$DEST"
echo "OauthGoCore.xcframework 已就绪: $DEST"
