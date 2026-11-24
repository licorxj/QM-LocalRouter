#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"

command -v go >/dev/null || { echo "[ERROR] Go 1.24+ not found"; exit 1; }

if [ ! -f frontend/dist/index.html ]; then
  echo "[setup] frontend/dist missing. Building frontend..."
  (cd frontend && npm install && npm run build)
fi

mkdir -p data
bash scripts/build.sh dev
echo "[done] Installed. Run ./start.sh"
