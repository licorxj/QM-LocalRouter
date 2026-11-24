@echo off
title LocalRouter (Go) - Stop
setlocal
tasklist /FI "IMAGENAME eq localrouter.exe" | find /I "localrouter.exe" >nul
if %ERRORLEVEL% NEQ 0 (
  echo [stop] localrouter.exe is not running.
  exit /b 0
)
taskkill /IM localrouter.exe /F
exit /b %ERRORLEVEL%
