#!/usr/bin/env bash
set -euo pipefail
pkill -f '/localrouter( |$)' || true
echo "[stop] done"
