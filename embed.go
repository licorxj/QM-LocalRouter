package main

import "embed"

// frontendFS 把构建好的前端产物编进二进制，实现真正的单文件分发。
// all: 前缀确保隐藏文件（如 .vite 清单）也被包含。
//
//go:embed all:frontend/dist
var frontendFS embed.FS
