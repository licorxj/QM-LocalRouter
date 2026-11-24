@echo off
title LocalRouter (Go) - Installation
setlocal enabledelayedexpansion
cd /d "%~dp0"

where go >nul 2>&1
if !ERRORLEVEL! NEQ 0 (
  echo [ERROR] Go 1.24+ not found. Install from https://go.dev/dl/
  exit /b 1
)

if not exist "frontend\dist\index.html" (
  echo [setup] frontend\dist missing. Building frontend...
  pushd frontend
  call npm install
  if !ERRORLEVEL! NEQ 0 ( popd & exit /b 1 )
  call npm run build
  if !ERRORLEVEL! NEQ 0 ( popd & exit /b 1 )
  popd
)

if not exist "data" mkdir data

echo [setup] Building localrouter.exe...
call "%~dp0scripts\build.bat" dev
if !ERRORLEVEL! NEQ 0 exit /b 1

echo.
echo [done] Installed. Run start.bat, then open http://127.0.0.1:12002
echo [done] To reuse Python data: set LOCALROUTER_DATA_DIR=Y:\ApiRouteManeger\backend\data
exit /b 0
