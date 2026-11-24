# -*- coding: utf-8 -*-
"""导出 Python provider_registry 的支持平台模板到 Go 内嵌 JSON。

Usage:
    & "Y:/ApiRouteManeger/backend/venv/Scripts/python.exe" -I "Y:/localrouter-go/scripts/export_provider_templates.py"
"""
import dataclasses
import json
import sys

sys.path.insert(0, 'Y:/ApiRouteManeger/backend')
from app.services.provider_registry import get_all_providers  # noqa: E402

OUT = r'Y:/localrouter-go/internal/peripherals/data/supported_providers.json'


def to_dict(info):
    if dataclasses.is_dataclass(info):
        return dataclasses.asdict(info)
    if hasattr(info, '__dict__'):
        return dict(info.__dict__)
    return dict(info)


items = sorted((to_dict(info) for info in get_all_providers().values()), key=lambda x: x.get('id', ''))
with open(OUT, 'w', encoding='utf-8') as f:
    json.dump(items, f, ensure_ascii=False, indent=2)
print('exported', len(items), 'providers ->', OUT)
