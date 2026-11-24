# -*- coding: utf-8 -*-
"""Record golden pairs for opencode.py pure functions.

Usage:
    Y:/ApiRouteManeger/backend/venv/Scripts/python.exe -I record_opencode_golden.py

Freeze time.time() and uuid.uuid4() for deterministic ids/created.
"""
import base64
import json
import os
import sys
import types
import uuid as _real_uuid

SRC = r"Y:/ApiRouteManeger/backend/app/services/opencode.py"
OUT_DIR = r"Y:/localrouter-go/testdata/opencode"
FROZEN_TS = 1700000000

# stub ssl_relax
_app = types.ModuleType("app")
_utils = types.ModuleType("app.utils")
_ssl = types.ModuleType("app.utils.ssl_relax")
_ssl.get_client = lambda url: None
_utils.ssl_relax = _ssl
_app.utils = _utils
sys.modules["app"] = _app
sys.modules["app.utils"] = _utils
sys.modules["app.utils.ssl_relax"] = _ssl

ns = {"__name__": "opencode_golden"}
with open(SRC, "r", encoding="utf-8") as f:
    exec(f.read(), ns)

class _FrozenTime:
    @staticmethod
    def time():
        return FROZEN_TS

class _DetUUID:
    _n = 0

    @classmethod
    def uuid4(cls):
        cls._n += 1
        return _real_uuid.UUID(int=cls._n)

def reset_uuid():
    _DetUUID._n = 0

ns["time"] = _FrozenTime
ns["uuid"] = _DetUUID

_error_message = ns["_error_message"]
_auth_header = ns["_auth_header"]
_normalize_effort = ns["_normalize_effort"]
_short_id = ns["_short_id"]
_normalize_text = ns["_normalize_text"]
_extract_image_parts = ns["_extract_image_parts"]
_tool_registry = ns["_tool_registry"]
_tool_system_section = ns["_tool_system_section"]
_parse_tool_calls = ns["_parse_tool_calls"]
resolve_model = ns["OpenCodeClient"]._resolve_model
build_parts = ns["OpenCodeClient"]._build_parts
poll_snapshot = ns["OpenCodeClient"]._poll_snapshot

def unary(fn):
    return lambda cases: [(n, [a], fn(a)) for n, a in cases]

CASES = {}

CASES["error_message"] = unary(_error_message)([
    ("str", "boom"),
    ("nested", {"name": "E", "data": {"message": "inner"}}),
    ("flat", {"message": "flat"}),
    ("none", None),
])
CASES["auth_header"] = unary(_auth_header)([
    ("empty", ""),
    ("password", "secret"),
    ("special", "p@ss:word"),
])
CASES["effort"] = unary(_normalize_effort)([
    ("none", "none"), ("minimal", "minimal"), ("low", "LOW"),
    ("high", "xhigh"), ("unknown", "ultra"), ("empty", ""),
])
CASES["normalize_text"] = unary(_normalize_text)([
    ("none", None), ("str", "hello"),
    ("parts", [{"type": "text", "text": "a"}, {"type": "input_text", "text": "b"},
               "plain", {"type": "image_url", "image_url": {}}]),
])
CASES["image_parts"] = unary(_extract_image_parts)([
    ("none", None),
    ("data_url", [{"type": "image_url", "image_url": {"url": "data:image/png;base64,AAAA"}}]),
    ("anthropic", [{"type": "image", "source": {"type": "base64", "media_type": "image/jpeg", "data": "BBBB"}}]),
    ("remote_skip", [{"type": "image_url", "image_url": {"url": "https://x/y.png"}}]),
])
CASES["model"] = unary(resolve_model)([
    ("no_slash", "ling-3.1-flash-free"),
    ("with_slash", "opencode/ling-3.1-flash-free"),
    ("empty", ""),
    ("multi_slash", "p/mid/extra"),
])

TOOLS = [{"type": "function", "function": {
    "name": "get_weather", "description": "Get weather",
    "parameters": {"type": "object", "properties": {"city": {"type": "string"}}}}}]
CASES["tool_registry"] = unary(_tool_registry)([
    ("empty", []),
    ("one", TOOLS),
    ("no_name", [{"type": "function", "function": {}}]),
])
CASES["tool_section"] = []
for name, reg, forced in [
    ("empty", [], None),
    ("one", _tool_registry(TOOLS), None),
    ("forced", _tool_registry(TOOLS), "get_weather"),
]:
    CASES["tool_section"].append((name, [reg, forced], _tool_system_section(reg, forced)))

# parse_tool_calls with frozen uuid for ids
CASES["parse_tools"] = []
for name, text, reg in [
    ("none", "plain text", _tool_registry(TOOLS)),
    ("one", 'before <tool_call>{"name":"get_weather","arguments":{"city":"X"}}</tool_call> after',
     _tool_registry(TOOLS)),
    ("array", '<tool_call>[{"name":"get_weather","arguments":{"city":"Y"}},{"name":"get_weather","arguments":{"city":"Z"}}]</tool_call>',
     _tool_registry(TOOLS)),
    ("unknown", '<tool_call>{"name":"nope","arguments":{}}</tool_call>', _tool_registry(TOOLS)),
    ("bad_json", '<tool_call>not json</tool_call>', _tool_registry(TOOLS)),
]:
    reset_uuid()
    CASES["parse_tools"].append((name, [text, reg], _parse_tool_calls(text, reg)))

# build_parts
CASES["build_parts"] = []
for name, msgs in [
    ("simple", [{"role": "user", "content": "hi"}, {"role": "assistant", "content": "hello"}]),
    ("system", [{"role": "system", "content": "rules"}, {"role": "user", "content": "q"}]),
    ("tool_result", [{"role": "assistant", "content": "a"}, {"role": "tool", "name": "t1", "content": "result"}]),
    ("with_image", [{"role": "user", "content": [
        {"type": "text", "text": "see"},
        {"type": "image_url", "image_url": {"url": "data:image/png;base64,AAAA"}}]}]),
]:
    CASES["build_parts"].append((name, [msgs], list(ns["OpenCodeClient"]._build_parts(None, msgs))))

# poll_snapshot
CASES["poll"] = []
for name, data in [
    ("simple", [{"info": {"role": "assistant", "finish": "stop"},
                 "parts": [{"type": "text", "text": "answer"}, {"type": "reasoning", "text": "think"}]}]),
    ("error", {"messages": [{"info": {"role": "assistant", "error": {"message": "oops"}}, "parts": []}]}),
    ("incomplete", [{"info": {"role": "assistant"}, "parts": [{"type": "text", "text": "partial"}]}]),
]:
    CASES["poll"].append((name, [data], poll_snapshot(data)))

# short_id / tool_call_id (frozen)
CASES["short_id"] = []
reset_uuid()
CASES["short_id"].append(("first", [], _short_id()))
CASES["short_id"].append(("second", [], _short_id()))

# ---- write ----------------------------------------------------------------
os.makedirs(OUT_DIR, exist_ok=True)
total = 0
for group, cases in CASES.items():
    out = []
    for name, args, expected in cases:
        out.append({"name": name, "args": args, "expected": expected})
        total += 1
    with open(os.path.join(OUT_DIR, group + ".json"), "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2)
    print("%s: %d" % (group, len(out)))
print("TOTAL", total)
