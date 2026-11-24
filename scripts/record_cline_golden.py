# -*- coding: utf-8 -*-
"""Record golden pairs for cline.py pure functions and client flows.

Usage:
    & "Y:/ApiRouteManeger/backend/venv/Scripts/python.exe" -I "Y:/localrouter-go/scripts/record_cline_golden.py"

Freeze time.time() and uuid.uuid4() so session_id / chatcmpl ids / created
are byte-exact reproducible from Go. httpx is stubbed with in-memory routes.
"""
import asyncio
import json
import os
import sys
import types
import uuid as _real_uuid

SRC = r"Y:/ApiRouteManeger/backend/app/services/cline.py"
OUT_DIR = r"Y:/localrouter-go/testdata/cline"
FROZEN_TS = 1700000000


# ---- httpx stub -----------------------------------------------------------
class StubResponse:
    def __init__(self, status=200, headers=None, body=None, lines=None, text=""):
        self.status_code = status
        self.headers = headers or {}
        self.body = body
        self.lines = lines or []
        self.text = text

    def json(self):
        return self.body

    async def aiter_lines(self):
        for line in self.lines:
            yield line


ROUTES = {}


class StubAsyncClient:
    def __init__(self, *a, **kw):
        pass

    async def __aenter__(self):
        return self

    async def __aexit__(self, *a):
        return False

    async def get(self, url, headers=None):
        for suffix, response in ROUTES.items():
            if url.endswith(suffix):
                return response
        return StubResponse(status=404, text="not found")

    async def post(self, url, headers=None, json=None):
        response = ROUTES.get("/chat/completions")
        return response if response is not None else StubResponse(status=404, text="not found")


_httpx = types.ModuleType("httpx")
_httpx.AsyncClient = StubAsyncClient
_httpx.Response = StubResponse
_httpx.TimeoutException = type("TimeoutException", (Exception,), {})
_httpx.HTTPError = type("HTTPError", (Exception,), {})
sys.modules["httpx"] = _httpx

ns = {"__name__": "cline_golden"}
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

CLIENT = ns["ClineClient"]
short_id = ns["_short_id"]
session_id = ns["_session_id"]
unwrap = ns["_unwrap"]
build_body = CLIENT._build_body
normalize = CLIENT._normalize_completion
headers = CLIENT._headers
force_prefixes = ns["_FORCE_STREAM_PREFIXES"]

CASES = {}


def add(group, name, args, expected):
    CASES.setdefault(group, []).append((name, list(args), expected))


def sse(lines):
    return "\n".join(lines)


# ---- ids ------------------------------------------------------------------
reset_uuid()
add("ids", "short", [], short_id())
add("ids", "session", [], session_id())

# ---- unwrap ---------------------------------------------------------------
for name, obj in [
    ("plain", {"id": "c1", "choices": [{"index": 0}]}),
    ("wrapped", {"data": {"id": "c2", "choices": []}}),
    ("wrapped_usage", {"data": {"usage": {"total_tokens": 3}}}),
    ("wrapped_empty", {"data": {}}),
    ("data_not_dict", {"data": [1, 2]}),
    ("nested", {"data": {"data": {"id": "c3"}}}),
]:
    add("unwrap", name, [obj], unwrap(obj))

# ---- headers --------------------------------------------------------------
for name, token, sid in [
    ("normal", "jwt-token", "sess_abc123"),
    ("empty", "", "sess_empty"),
    ("special", "a.b-c_d", "sess_特殊"),
]:
    add("headers", name, [token, sid], headers(CLIENT(access_token=token), sid))

# ---- force stream ---------------------------------------------------------
for name, model, stream in [
    ("free_plain", "deepseek/deepseek-v4-flash", False),
    ("free_cline", "cline-free/deepseek-v4.1-flash", False),
    ("free_pass", "cline-pass/x", False),
    ("paid", "gpt-5", False),
    ("already_stream", "gpt-5", True),
    ("prefix_like", "deepseekish/x", False),
]:
    force = (not stream) and any(model.startswith(p) for p in force_prefixes)
    add("force_stream", name, [model, stream], force)

# ---- build body -----------------------------------------------------------
reset_uuid()
BODY_CASES = [
    ("basic", [{"role": "user", "content": "hi"}], "gpt-5", False, None, "high", None),
    ("free", [{"role": "user", "content": "hi"}], "cline-free/x", True, None, "", None),
    ("extra", [{"role": "user", "content": "hi"}], "gpt-5", False, None, "low",
     {"temperature": 0.1, "top_p": 0.9, "tools": [{"type": "function"}],
      "tool_choice": "auto", "stop": ["END"], "presence_penalty": 0.2,
      "frequency_penalty": 0.3, "response_format": {"type": "json_object"},
      "user": "u1", "n": 2, "seed": 42, "unknown": "skip", "stream": False,
      "reasoning_effort": "ignored"}),
    ("temperature_zero", [], "gpt-5", False, 0.0, "high", {"temperature": 0.9}),
    ("temperature_override", [], "gpt-5", False, 0.25, "high", {"temperature": 0.9}),
    ("max_tokens_stripped", [], "gpt-5", False, None, "high",
     {"max_tokens": 100, "max_completion_tokens": 200, "temperature": None}),
]
for name, messages, model, stream, temp, effort, extra in BODY_CASES:
    add("build_body", name, [messages, model, stream, temp, effort, extra],
        build_body(CLIENT(), messages, model, stream=stream, temperature=temp,
                   reasoning_effort=effort, extra=extra))

# ---- model catalog --------------------------------------------------------
for name, data, recommended in [
    ("basic", {"data": [
        {"id": "deepseek/deepseek-v4-flash"},
        {"id": "z-ai/glm-5.2:free"},
        {"id": "gpt-5"},
        {"id": "x:y:batch"},
        {"id": ""},
    ]}, {"free": [{"id": "extra:free"}, {"id": "gpt-5"}]}),
    ("whitelist", {"data": [
        {"id": "cline-free/deepseek-v4.1-flash"},
        {"id": "xiaomi/mimo-v2.5"},
        {"id": "minimax/minimax-m3"},
    ]}, {"free": [{"id": "cline-free/deepseek-v4.1-flash"}]}),
    ("empty", {"data": []}, {}),
    ("malformed", {"data": [{"id": None}, "oops", {"id": "a:free"}]},
     {"free": [None, {"id": "b:free"}]}),
]:
    ROUTES.clear()
    ROUTES["/models"] = StubResponse(200, body=data)
    ROUTES["/ai/cline/recommended-models"] = StubResponse(200, body=recommended)
    add("filter_models", name, [data, recommended], asyncio.run(CLIENT().list_models()))

# ---- normalize completion -------------------------------------------------
reset_uuid()
for name, data, model in [
    ("reasoning", {"id": "c1", "choices": [{"index": 0, "message": {
        "role": "assistant", "content": "hi", "reasoning": "think"}}],
        "usage": {"prompt_tokens": 1}}, "gpt-5"),
    ("no_usage", {"id": "c2", "choices": []}, "gpt-5"),
    ("missing_id", {"choices": [{"index": 2, "message": {"role": "assistant", "content": None}}]},
     "cline-free/x"),
    ("already_normalized", {"id": "c4", "choices": [{"message": {
        "reasoning": "r", "reasoning_content": "keep"}}],
        "usage": {}}, "gpt-5"),
]:
    add("normalize", name, [data, model], CLIENT._normalize_completion(data, model))

# ---- aggregate SSE --------------------------------------------------------
reset_uuid()
AGG_CASES = [
    ("basic", [
        "data: " + json.dumps({"choices": [{"delta": {"content": "hel"}}]}),
        "data: " + json.dumps({"choices": [{"delta": {"content": "lo"}}]}),
        "data: " + json.dumps({"choices": [{"delta": {}, "finish_reason": "stop"}]}),
        "data: [DONE]",
    ]),
    ("reasoning_only", [
        "data: " + json.dumps({"choices": [{"delta": {"reasoning": "think"}}]}),
        "data: [DONE]",
    ]),
    ("tool_calls", [
        "data: " + json.dumps({"choices": [{"delta": {"tool_calls": [
            {"index": 0, "id": "call_1", "type": "function",
             "function": {"name": "get", "arguments": "{\"x\":"}}]}}]}),
        "data: " + json.dumps({"choices": [{"delta": {"tool_calls": [
            {"index": 0, "function": {"arguments": "1}"}}]}}]}),
        "data: " + json.dumps({"choices": [{"delta": {}, "finish_reason": "tool_calls"}]}),
        "data: [DONE]",
    ]),
    ("wrapped_and_noise", [
        "event: message",
        "data: " + json.dumps({"data": {"choices": [{"delta": {"content": "a"}}]}}),
        "data: not-json",
        ": ping",
        "data: " + json.dumps({"choices": [{"delta": {"content": "b"}}]}),
        "data: [DONE]",
    ]),
    ("empty", []),
    ("malformed_choice", [
        "data: " + json.dumps({"choices": ["bad"]}),
        "data: " + json.dumps({"choices": []}),
        "data: " + json.dumps({"choices": [{"delta": None, "finish_reason": "length"}]}),
    ]),
]
for name, lines in AGG_CASES:
    resp = StubResponse(200, headers={"content-type": "text/event-stream"}, lines=lines)
    add("aggregate", name, [lines, "gpt-5"],
        asyncio.run(CLIENT()._aggregate_sse(resp, "gpt-5")))

# ---- stream chunks --------------------------------------------------------
reset_uuid()
STREAM_CASES = [
    ("basic", [
        "data: " + json.dumps({"id": "c1", "choices": [{"delta": {"content": "hi"}}]}),
        "data: [DONE]",
    ]),
    ("wrapped", [
        "data: " + json.dumps({"data": {"choices": [{"delta": {"content": "a"}}]}}),
        "data: broken",
        "data: " + json.dumps({"choices": [{"delta": {"reasoning": "r"}}]}),
    ]),
]
for name, lines in STREAM_CASES:
    ROUTES.clear()
    ROUTES["/chat/completions"] = StubResponse(200, headers={"content-type": "text/event-stream"}, lines=lines)

    async def collect():
        return [chunk async for chunk in CLIENT().stream_chunks(
            [{"role": "user", "content": "hi"}], "gpt-5", extra={})]

    add("stream_chunks", name, [lines, "gpt-5"], asyncio.run(collect()))

# ---- chat completion ------------------------------------------------------
reset_uuid()
CHAT_CASES = [
    ("forced_stream", "deepseek/deepseek-v4-flash", False, None, None,
     StubResponse(200, headers={"content-type": "text/event-stream"}, lines=[
         "data: " + json.dumps({"choices": [{"delta": {"content": "ok"}}]}),
         "data: [DONE]",
     ])),
    ("json", "gpt-5", False, None, None,
     StubResponse(200, headers={"content-type": "application/json"},
                  body={"id": "c9", "choices": [{"message": {
                      "role": "assistant", "content": "yo", "reasoning": "th"}}],
                      "usage": {"total_tokens": 4}})),
    ("wrapped_json", "gpt-5", False, None, None,
     StubResponse(200, headers={"content-type": "application/json"},
                  body={"data": {"id": "c10", "choices": [], "usage": None}})),
    ("stream_true", "gpt-5", True, 0.3, "low",
     StubResponse(200, headers={"content-type": "text/event-stream"}, lines=[
         "data: " + json.dumps({"choices": [{"delta": {"content": "x"},
                                            "finish_reason": "stop"}]}),
         "data: [DONE]",
     ])),
]
for name, model, stream, temp, effort, response in CHAT_CASES:
    ROUTES.clear()
    ROUTES["/chat/completions"] = response
    add("chat", name, [model, stream, temp, effort, response.lines, response.body],
        asyncio.run(CLIENT().chat_completion(
            [{"role": "user", "content": "hi"}], model, stream=stream,
            temperature=temp, reasoning_effort=effort, extra={})))

# ---- health ---------------------------------------------------------------
for name, status in [("ok", 200), ("bad", 503)]:
    ROUTES.clear()
    ROUTES["/models"] = StubResponse(status)
    add("health", name, [status], asyncio.run(CLIENT().health()))

# ---- write ----------------------------------------------------------------
os.makedirs(OUT_DIR, exist_ok=True)
total = 0
for group, cases in CASES.items():
    out = [{"name": n, "args": a, "expected": e} for n, a, e in cases]
    with open(os.path.join(OUT_DIR, group + ".json"), "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2)
    print("%s: %d" % (group, len(out)))
    total += len(out)
print("TOTAL", total)
