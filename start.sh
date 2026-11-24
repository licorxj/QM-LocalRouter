#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

if [ ! -x ./localrouter ]; then
  echo "[start] localrouter not found, building..."
  bash scripts/build.sh dev
fi

echo "[start] Launching http://127.0.0.1:12002"
exec ./localrouter
