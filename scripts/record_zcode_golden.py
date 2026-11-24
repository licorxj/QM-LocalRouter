# -*- coding: utf-8 -*-
"""Record golden pairs for zcode.py pure functions + export SYSTEM_BLOCKS_JSON.

Usage:
    Y:/ApiRouteManeger/backend/venv/Scripts/python.exe -I record_zcode_golden.py

Freeze time.time() and uuid.uuid4() so chat_headers / anth_event_to_openai /
normalize_body outputs are byte-exact reproducible from Go.
"""
import base64
import json
import os
import sys
import types
import uuid as _real_uuid

SRC = r"Y:/ApiRouteManeger/backend/app/services/zcode.py"
SYS_SRC = r"Y:/ApiRouteManeger/backend/app/services/zcode_system.py"
OUT_DIR = r"Y:/localrouter-go/testdata/zcode"

FROZEN_TS = 1700000000

# ---- stubs for -I mode (no local app package) -----------------------------
ns_sys = {"__name__": "zcode_system_golden"}
with open(SYS_SRC, "r", encoding="utf-8") as f:
    exec(f.read(), ns_sys)
SYSTEM_BLOCKS_JSON = ns_sys["SYSTEM_BLOCKS_JSON"]

_app = types.ModuleType("app")
_svc = types.ModuleType("app.services")
_ssl = types.ModuleType("app.utils.ssl_relax")
_ssl.get_client = lambda url: None
_utils = types.ModuleType("app.utils")
_utils.ssl_relax = _ssl
_app.services = _svc
_app.utils = _utils
sys.modules["app"] = _app
sys.modules["app.services"] = _svc
sys.modules["app.utils"] = _utils
sys.modules["app.utils.ssl_relax"] = _ssl

# zcode.py uses `from app.services.zcode_system import SYSTEM_BLOCKS_JSON`
mod_zsys = types.ModuleType("app.services.zcode_system")
mod_zsys.SYSTEM_BLOCKS_JSON = SYSTEM_BLOCKS_JSON
sys.modules["app.services.zcode_system"] = mod_zsys

ns = {"__name__": "zcode_golden"}
with open(SRC, "r", encoding="utf-8") as f:
    exec(f.read(), ns)

# ---- freeze nondeterminism ------------------------------------------------
class _FrozenTime:
    @staticmethod
    def time():
        return FROZEN_TS


class _DetUUID:
    _n = 0
    NAMESPACE_DNS = _real_uuid.NAMESPACE_DNS

    @classmethod
    def uuid4(cls):
        cls._n += 1
        return _real_uuid.UUID(int=cls._n)

    @classmethod
    def uuid5(cls, ns, name):
        return _real_uuid.uuid5(ns, name)


def reset_uuid():
    _DetUUID._n = 0


ns["time"] = _FrozenTime
ns["uuid"] = _DetUUID

jwt_sub = ns["jwt_sub"]
jwt_exp = ns["jwt_exp"]
device_mid = ns["device_mid"]
session_id_for = ns["session_id_for"]
chat_headers = ns["chat_headers"]
map_model = ns["map_model"]
openai_to_anthropic = ns["openai_to_anthropic"]
normalize_body = ns["normalize_body"]
peek_json_code = ns["peek_json_code"]
_map_error = ns["_map_error"]
_usage_from = ns["_usage_from"]
anth_event_to_openai = ns["anth_event_to_openai"]
anthropic_message_to_openai = ns["anthropic_message_to_openai"]


def C(name, *args):
    return name, list(args)


def unary(fn):
    return lambda cases: [(n, [a], fn(a)) for n, a in cases]


CASES = {}

# A minimal fake JWT (header.payload.sig) with known sub/exp.
def make_jwt(sub, exp=1799999999, user_id="u-123"):
    import base64 as b64
    payload = json.dumps({"sub": sub, "user_id": user_id, "exp": exp}, separators=(",", ":"))
    enc = b64.urlsafe_b64encode(payload.encode()).decode().rstrip("=")
    return "hdr." + enc + ".sig"


JWT = make_jwt("cba5f9ae-e7a5-42a0-acd4-dbc8c427c4fd")

CASES["jwt_sub"] = unary(jwt_sub)([
    ("normal", JWT),
    ("no_sub", make_jwt("")),
    ("garbage", "not-a-jwt"),
    ("empty", ""),
])
CASES["jwt_exp"] = unary(jwt_exp)([
    ("normal", JWT),
    ("no_exp", "hdr." + base64.urlsafe_b64encode(b'{"sub":"x"}').decode().rstrip("=") + ".sig"),
    ("garbage", "nope"),
])
CASES["device_mid"] = unary(device_mid)([
    ("normal", JWT),
    ("fallback", "raw-token-string"),
])
CASES["session_id"] = unary(session_id_for)([
    ("normal", device_mid(JWT)),
    ("empty", ""),
])
CASES["map_model"] = unary(map_model)([
    ("lower_glm", "glm-5.3"),
    ("alias_fable", "fable"),
    ("alias_opus", "claude-opus-5-5"),
    ("alias_sonnet", "claude-sonnet-4-6"),
    ("upper_glm", "GLM-5.3"),
    ("unknown", "some-model"),
    ("empty", ""),
])
CASES["peek_code"] = unary(peek_json_code)([
    ("waf", '{"code":3012,"msg":"blocked"}'),
    ("nested", '{"error":{"code":1005}}'),
    ("regex", 'some text "code" : "3007" trailing'),
    ("none", '{"ok":true}'),
    ("bad", 'not json'),
])

# chat_headers with frozen uuid
CASES["chat_headers"] = []
for cname, jwt, mid, qid, trid, rid in [
    ("defaults", JWT, "", "", "", ""),
    ("explicit", JWT, "dev-mid-1", "q-1", "t-1", "r-1"),
]:
    reset_uuid()
    CASES["chat_headers"].append((cname, [jwt, mid, qid, trid, rid], chat_headers(jwt, mid, qid, trid, rid)))

# openai_to_anthropic
BASE_REQ = {"model": "GLM-5.3", "messages": [{"role": "user", "content": "hi"}]}
CASES["o2a"] = []
for cname, req in [
    ("minimal", dict(BASE_REQ)),
    ("system_and_tools", {
        "model": "glm-5.3", "max_tokens": 5000, "temperature": 0.7, "top_p": 0.9,
        "reasoning_effort": "high", "stop": ["END"],
        "messages": [
            {"role": "system", "content": "be brief"},
            {"role": "developer", "content": "dev rule"},
            {"role": "user", "content": "weather?"},
        ],
        "tools": [{"type": "function", "function": {
            "name": "get_weather", "description": "Get weather",
            "parameters": {"type": "object", "properties": {"city": {"type": "string"}}}}}],
        "tool_choice": "auto",
    }),
    ("tool_result", {
        "model": "GLM-5.3",
        "messages": [
            {"role": "assistant", "content": "", "tool_calls": [
                {"id": "tc-1", "type": "function", "function": {"name": "f", "arguments": '{"a":1}'}}]},
            {"role": "tool", "tool_call_id": "tc-1", "content": "result"},
        ],
    }),
    ("image_data", {
        "model": "GLM-5.3",
        "messages": [{"role": "user", "content": [
            {"type": "text", "text": "see"},
            {"type": "image_url", "image_url": {"url": "data:image/png;base64,AAAA"}},
        ]}],
    }),
    ("thinking", {
        "model": "GLM-5.3", "thinking": {"type": "adaptive"},
        "messages": [{"role": "user", "content": "x"}],
    }),
]:
    CASES["o2a"].append((cname, [req], openai_to_anthropic(req)))

# normalize_body (full fingerprint normalization, uses SYSTEM_BLOCKS_JSON + uuid)
CASES["normalize"] = []
for cname, body in [
    ("minimal", openai_to_anthropic(dict(BASE_REQ))),
    ("with_client_system", openai_to_anthropic({
        "model": "glm-5.3",
        "messages": [
            {"role": "system", "content": "My custom rule"},
            {"role": "user", "content": "hi"},
        ],
    })),
    ("billing_header_ignored", openai_to_anthropic({
        "model": "GLM-5.3",
        "messages": [
            {"role": "system", "content": "x-anthropic-billing-header: abc"},
            {"role": "user", "content": "hi"},
        ],
    })),
    ("tool_calls", openai_to_anthropic({
        "model": "GLM-5.3",
        "messages": [
            {"role": "user", "content": "x"},
            {"role": "assistant", "content": "", "tool_calls": [
                {"id": "tc-1", "type": "function", "function": {"name": "f", "arguments": '{"a":1}'}}]},
        ],
    })),
]:
    reset_uuid()
    CASES["normalize"].append((cname, [body, JWT], normalize_body(body, JWT)))

# error mapping
CASES["map_error"] = []
for cname, status, code, msg, retry in [
    ("waf405", 405, None, "unusual activity", None),
    ("waf3012", 200, 3012, "blocked", None),
    ("rate429", 429, None, "slow down", 5),
    ("quota1005", 200, 1005, "exceed quota", None),
    ("quota1113", 429, 1113, "quota", None),
    ("captcha", 200, 3007, "verify", None),
    ("server500", 500, None, "boom", None),
    ("other400", 400, None, "bad", None),
]:
    e = _map_error(status, code, msg, retry)
    CASES["map_error"].append((cname, [status, code, msg, retry],
                               {"status": e.status, "message": e.message, "code": e.code, "retry_after": e.retry_after}))

# response conversion
CASES["usage"] = unary(_usage_from)([
    ("normal", {"input_tokens": 10, "output_tokens": 20}),
    ("missing", {}),
])
CASES["anth_event"] = []
for cname, ev, data in [
    ("message_start", "message_start", {"message": {"usage": {"input_tokens": 10, "output_tokens": 0}}}),
    ("text_delta", "content_block_delta", {"index": 0, "delta": {"type": "text_delta", "text": "hi"}}),
    ("thinking_delta", "content_block_delta", {"delta": {"type": "thinking_delta", "thinking": "hmm"}}),
    ("tool_start", "content_block_start", {"index": 1, "content_block": {"type": "tool_use", "id": "tc-1", "name": "f"}}),
    ("tool_arg", "content_block_delta", {"index": 1, "delta": {"type": "input_json_delta", "partial_json": '{"a":'}}),
    ("msg_delta", "message_delta", {"delta": {"stop_reason": "tool_use"}, "usage": {"input_tokens": 10, "output_tokens": 5}}),
    ("msg_stop", "message_stop", {}),
    ("unknown", "ping", {}),
]:
    CASES["anth_event"].append((cname, [ev, data, "chatcmpl-FIXED", "GLM-5.3"],
                                anth_event_to_openai(ev, data, "chatcmpl-FIXED", "GLM-5.3")))
CASES["anth_message"] = []
for cname, data in [
    ("text", {"id": "msg-1", "content": [{"type": "text", "text": "hello"}],
              "stop_reason": "end_turn", "usage": {"input_tokens": 3, "output_tokens": 4}}),
    ("thinking", {"id": "msg-2", "content": [{"type": "thinking", "thinking": "reason"},
                                             {"type": "text", "text": "answer"}],
                  "stop_reason": "max_tokens"}),
    ("tools", {"id": "msg-3", "content": [
        {"type": "tool_use", "id": "tc-1", "name": "f", "input": {"a": 1}}],
               "stop_reason": "tool_use"}),
]:
    CASES["anth_message"].append((cname, [data, "GLM-5.3"], anthropic_message_to_openai(data, "GLM-5.3")))

# ---- write ----------------------------------------------------------------
os.makedirs(OUT_DIR, exist_ok=True)

# system blocks raw text (must match byte-for-byte)
with open(os.path.join(OUT_DIR, "system_blocks.json"), "w", encoding="utf-8", newline="") as f:
    f.write(SYSTEM_BLOCKS_JSON)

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
