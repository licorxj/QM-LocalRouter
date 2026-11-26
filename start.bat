@echo off
title LocalRouter (Go)
setlocal enabledelayedexpansion
cd /d "%~dp0"

if not exist "localrouter.exe" (
  echo [start] localrouter.exe not found, building...
  call "%~dp0scripts\build.bat" dev
  if !ERRORLEVEL! NEQ 0 exit /b 1
)

echo [start] Launching http://127.0.0.1:12003
start "" "http://127.0.0.1:12003"
".\localrouter.exe"
exit /b !ERRORLEVEL!
