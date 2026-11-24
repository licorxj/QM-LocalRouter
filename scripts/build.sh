#!/usr/bin/env bash
# LocalRouter (Go) 构建（Windows/Linux/macOS 通用）
# 用法: scripts/build.sh [版本号] [输出文件名]
set -euo pipefail

VERSION="${1:-dev}"
OUT="${2:-localrouter}"

# C 盘若满，缓存必须指向有空间的盘
export GOMODCACHE="${GOMODCACHE:-G:/gocache/mod}"
export GOCACHE="${GOCACHE:-G:/gocache/build}"

CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/licorxj/localrouter/internal/version.Version=${VERSION}" \
  -o "${OUT}" .

echo "[build] 完成: ${OUT}  版本=${VERSION}"
