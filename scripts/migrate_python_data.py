# -*- coding: utf-8 -*-
"""把 Python 版 LocalRouter 的 data 目录迁移到 Go 版。

默认源：Y:/ApiRouteManeger/backend/data
默认目标：Y:/localrouter-go/data（或环境变量 LOCALROUTER_DATA_DIR）

用法（先停止两端进程）：
    & "X:/ProgramData/Python312/python.exe" -I "Y:/localrouter-go/scripts/migrate_python_data.py"

app.db 使用 sqlite3.Connection.backup() 做一致性快照，避免直接复制 WAL 造成损坏。
"""
from __future__ import annotations

import os
import shutil
import sqlite3
import sys
import tempfile
from pathlib import Path

SRC = Path(os.environ.get("LOCALROUTER_PY_DATA", r"Y:/ApiRouteManeger/backend/data"))
DST = Path(os.environ.get("LOCALROUTER_DATA_DIR", r"Y:/localrouter-go/data"))

SKIP_FILES = {"app.db", "app.db-shm", "app.db-wal", "run_test_free_models.db", "desktop.log"}


def backup_db(src: Path, dst: Path) -> tuple[int, int]:
    if not src.exists():
        raise FileNotFoundError(src)
    dst.parent.mkdir(parents=True, exist_ok=True)
    for suffix in ("-wal", "-shm"):
        stale = Path(str(dst) + suffix)
        if stale.exists():
            stale.unlink()
    fd, tmp_name = tempfile.mkstemp(prefix="app.db.migrate.", dir=str(dst.parent))
    os.close(fd)
    tmp = Path(tmp_name)
    s = d = c = None
    try:
        # mode=ro 仍会读取 -wal/-shm，backup() 得到事务一致快照。
        source_uri = f"file:{src.as_posix()}?mode=ro"
        s = sqlite3.connect(source_uri, uri=True)
        d = sqlite3.connect(tmp)
        s.backup(d)
        d.commit()
    finally:
        if d is not None:
            d.close()
        if s is not None:
            s.close()
    os.replace(tmp, dst)
    try:
        c = sqlite3.connect(dst)
        providers = c.execute("SELECT COUNT(*) FROM providers").fetchone()[0]
        keys = c.execute("SELECT COUNT(*) FROM api_keys").fetchone()[0]
    finally:
        if c is not None:
            c.close()
    return providers, keys


def main() -> None:
    if not SRC.is_dir():
        raise SystemExit(f"源目录不存在: {SRC}")
    DST.mkdir(parents=True, exist_ok=True)

    for item in SRC.iterdir():
        if item.name in SKIP_FILES:
            continue
        target = DST / item.name
        if item.is_dir():
            if target.exists():
                shutil.rmtree(target)
            shutil.copytree(item, target)
        elif item.is_file():
            shutil.copy2(item, target)
        print(f"copied {item.name}")

    providers, keys = backup_db(SRC / "app.db", DST / "app.db")
    print(f"app.db snapshot ok: providers={providers} keys={keys}")
    print(f"migrated {SRC} -> {DST}")


if __name__ == "__main__":
    main()
