@echo off
REM LocalRouter (Go) Windows 构建脚本
REM 用法: scripts\build.bat [版本号]  例如 scripts\build.bat v3.1.0
setlocal

set VERSION=%~1
if "%VERSION%"=="" set VERSION=dev

REM C 盘若满，缓存必须指向有空间的盘；两个缓存目录可按需修改
if not defined GOMODCACHE set GOMODCACHE=G:\gocache\mod
if not defined GOCACHE set GOCACHE=G:\gocache\build

set CGO_ENABLED=0
go build -trimpath -ldflags "-s -w -X github.com/licorxj/localrouter/internal/version.Version=%VERSION%" -o localrouter.exe .

if errorlevel 1 (
  echo [build] 构建失败
  exit /b 1
)
echo [build] 完成: localrouter.exe  版本=%VERSION%
echo [build] 提示: 构建/发布前把前端产物放到 .\frontend\dist 即可被自动托管
