# -*- coding: utf-8 -*-
"""Record golden input->output pairs for qoder_proxy.py pure functions.

Usage:
    Y:/ApiRouteManeger/backend/venv/Scripts/python.exe -I record_qoder_golden.py

Why golden: the codec is a byte-exact protocol (custom base64 + AES-CBC +
RSA-PKCS1v15 + md5 signature).  Go must match Python byte for byte or the
upstream rejects the request.  We freeze time.time()/datetime/uuid so the
signature is deterministic and reproducible from the Go side.

The source module imports `app.utils.ssl_relax`, cryptography and httpx; -I
mode cannot import the local `app` package, so we exec the source in a
namespace with a stub for that import.  cryptography/httpx are installed in
the venv and import normally.
"""
import base64
import datetime as _dt
import json
import os
import sys
import types
import uuid as _real_uuid

SRC = r"Y:/ApiRouteManeger/backend/app/services/qoder_proxy.py"
OUT_DIR = r"Y:/localrouter-go/testdata/qoder"

FROZEN_TS = 1700000000  # 2023-11-14T22:13:20Z

# ---- stub app.utils.ssl_relax (not needed by pure functions) --------------
_app = types.ModuleType("app")
_utils = types.ModuleType("app.utils")
_sslrelax = types.ModuleType("app.utils.ssl_relax")
_sslrelax.get_client = lambda url: None
_utils.ssl_relax = _sslrelax
_app.utils = _utils
sys.modules["app"] = _app
sys.modules["app.utils"] = _utils
sys.modules["app.utils.ssl_relax"] = _sslrelax

# ---- load module ----------------------------------------------------------
ns = {"__name__": "qoder_proxy_golden"}
with open(SRC, "r", encoding="utf-8") as f:
    exec(f.read(), ns)

# ---- freeze nondeterministic sources -------------------------------------
class _FrozenTime:
    @staticmethod
    def time():
        return FROZEN_TS


class _FrozenDatetime(_dt.datetime):
    @classmethod
    def now(cls, tz=None):
        return _dt.datetime.fromtimestamp(FROZEN_TS, tz=tz)


class _DeterministicUUID:
    _n = 0

    @classmethod
    def uuid4(cls):
        cls._n += 1
        return _real_uuid.UUID(int=cls._n)


ns["time"] = _FrozenTime
ns["datetime"] = _FrozenDatetime
ns["uuid"] = _DeterministicUUID

qoder_encode = ns["qoder_encode"]
_swap = ns["_swap"]
_pkcs7_pad = ns["_pkcs7_pad"]
codec_headers = ns["codec_headers"]
prepare_request = ns["prepare_request"]
_unpack_envelope = ns["_unpack_envelope"]
_classify_inner_error = ns["_classify_inner_error"]
_queue_info = ns["_queue_info"]
_qoder_headers_from_creds = ns["_qoder_headers_from_creds"]


def norm(obj):
    if isinstance(obj, tuple):
        return [norm(x) for x in obj]
    if isinstance(obj, list):
        return [norm(x) for x in obj]
    if isinstance(obj, dict):
        return {k: norm(v) for k, v in obj.items()}
    if isinstance(obj, bytes):
        return {"bytes_base64": base64.b64encode(obj).decode("ascii")}
    return obj


def reset_uuid():
    _DeterministicUUID._n = 0


CASES = {}

# 1. _swap ------------------------------------------------------------------
def unary_case(group, fn):
    """Build cases for single-argument functions from (name, arg) pairs."""
    out = []
    for name, arg in group:
        out.append((name, [arg], fn(arg)))
    return out


CASES["swap"] = unary_case([
    ("len12", "abcdefghijkl"),
    ("len8", "abcdefgh"),
    ("len4", "abcd"),
    ("len1", "a"),
    ("len0", ""),
    ("len7", "abcdefg"),
], _swap)

# 2. qoder_encode -----------------------------------------------------------
CASES["encode"] = unary_case([
    ("ascii_short", "hi"),
    ("ascii_1", "a"),
    ("ascii_2", "ab"),
    ("ascii_3", "abc"),
    ("ascii_4", "abcd"),
    ("json", '{"parameters":{"enable_thinking":false}}'),
    ("unicode", "你好世界"),
    ("mixed", "hello 世界 👋"),
    ("long", "x" * 100),
], qoder_encode)

# 3. _pkcs7_pad -------------------------------------------------------------
CASES["pkcs7"] = unary_case([
    ("empty", b""),
    ("one", b"a"),
    ("15", b"a" * 15),
    ("16", b"a" * 16),
    ("17", b"a" * 17),
], _pkcs7_pad)

# 4. codec_headers (signature determinism) ---------------------------------
CREDS = {
    "userId": "u-1234567890",
    "accessToken": "device-token-abcdef",
    "machineId": "machine-001",
    "name": "Tester",
    "email": "tester@example.com",
}
MODELS_PATH = "/algo/api/v2/model/list?Encode=1"
CHAT_PATH = ("/algo/api/v2/service/pro/sse/agent_chat_generation"
             "?FetchKeys=llm_model_result&AgentId=agent_common&Encode=1")

CASES["codec_headers"] = []
for cname, path, body, cosy, ide in [
    ("models", MODELS_PATH, "", "1.1.75", ""),
    ("chat", CHAT_PATH, "ENCODEDBODY1234", "1.1.75", ""),
    ("chat_ide", CHAT_PATH, "wire$$payload", "1.1.75", "9.9.9"),
    ("no_algo", "/api/v2/other?x=1", "body", "1.1.75", ""),
]:
    reset_uuid()
    h = codec_headers(CREDS, path, body, cosy_version=cosy, ide_version=ide)
    CASES["codec_headers"].append((cname, [CREDS, path, body, cosy, ide], h))

# 5. prepare_request --------------------------------------------------------
MODEL_ROW = {
    "key": "qoder-model-x",
    "is_reasoning": True,
    "default_context_window": 128000,
    "context_config": {"default": {"is_default": True, "token_count": 64000}},
}
CASES["prepare_request"] = []
for cname, body, row in [
    ("minimal", {"messages": [{"role": "user", "content": "hi"}]}, MODEL_ROW),
    ("system_and_assistant", {
        "messages": [
            {"role": "system", "content": "be concise"},
            {"role": "user", "content": "hello"},
            {"role": "assistant", "content": "hi there"},
            {"role": "user", "content": "again"},
        ]}, MODEL_ROW),
    ("tools", {
        "messages": [{"role": "user", "content": "weather?"}],
        "tools": [{"type": "function", "function": {"name": "get_weather"}}],
        "tool_choice": "auto",
        "max_tokens": 1024,
    }, MODEL_ROW),
    ("no_tools_when_none", {
        "messages": [{"role": "user", "content": "x"}],
        "tools": [{"type": "function", "function": {"name": "f"}}],
        "tool_choice": "none",
    }, {"key": "m2", "is_reasoning": False}),
    ("content_blocks", {
        "messages": [{"role": "user", "content": [
            {"type": "text", "text": "part1"}, {"type": "text", "text": "part2"}]}],
        "max_completion_tokens": 512,
    }, MODEL_ROW),
]:
    reset_uuid()
    req = prepare_request(body, row)
    CASES["prepare_request"].append((cname, [body, row], req))

# 6. _classify_inner_error / _queue_info -----------------------------------
CASES["classify"] = []
for cname, status, msg, code in [
    ("version", 430, "too old", "430"),
    ("quota_code", 403, "failed", "112"),
    ("quota_text", 403, "额度已用尽", ""),
    ("daily", 403, "daily limit reached", "110"),
    ("safety", 400, "内容安全审核", ""),
    ("queue", 200, '{"isQueued":true,"retryAfterSeconds":45}', ""),
    ("plain", 500, "server error", ""),
]:
    e = _classify_inner_error(status, msg, code)
    CASES["classify"].append((cname, [status, msg, code],
                              None if e is None else {"status": e.status, "message": e.message,
                                                      "login_required": e.login_required}))

CASES["queue_info"] = []
for cname, text in [
    ("none", "ok"),
    ("code", "error 10605 happens"),
    ("queued", '{"queued":true}'),
    ("retry", "isQueued retryAfterSeconds:42"),
    ("retry_caps", "retry after 9999"),
]:
    CASES["queue_info"].append((cname, [text], _queue_info(text)))

# 7. _unpack_envelope -------------------------------------------------------
class _Resp:
    def __init__(self, status, content, ctype="application/json"):
        self.status_code = status
        self.content = content if isinstance(content, bytes) else content.encode("utf-8")
        self.headers = {"content-type": ctype}

    def json(self):
        return json.loads(self.content)


def envelope_case(name, status, content, ctype="application/json"):
    r = _Resp(status, content, ctype)
    try:
        out = norm(_unpack_envelope(r))
        CASES.setdefault("unpack", []).append((name, [status, content, ctype], {"ok": out}))
    except Exception as e:
        CASES.setdefault("unpack", []).append(
            (name, [status, content, ctype],
             {"error": {"status": getattr(e, "status", None),
                        "message": getattr(e, "message", str(e)),
                        "login_required": getattr(e, "login_required", False)}}))


envelope_case("plain_json", 200, '{"choices":[]}')
envelope_case("non200", 500, '{"message":"boom"}')
envelope_case("envelope_ok", 200,
              'data: {"statusCodeValue":200,"body":{"choices":[{"index":0,"delta":{"content":"hi"}}]}}\n\n')
envelope_case("envelope_multi", 200,
              'data: {"statusCodeValue":200,"body":{"choices":[]}}\n'
              'data: {"statusCodeValue":200,"body":{"choices":[]}}\n'
              'data: [DONE]\n')
envelope_case("envelope_error_403", 200,
              'data: {"statusCodeValue":403,"body":{"code":"112","message":"quota gone"}}\n')
envelope_case("envelope_error_401", 200,
              'data: {"statusCodeValue":401,"body":{"message":"login expired"}}\n')
envelope_case("envelope_queue", 200,
              'data: {"statusCodeValue":429,"body":{"message":"isQueued retryAfterSeconds:30"}}\n')
envelope_case("envelope_body_string", 200,
              'data: {"statusCodeValue":200,"body":"{\\"choices\\":[]}"}\n')

# 8. _qoder_headers_from_creds ---------------------------------------------
CASES["creds_map"] = [
    ("device_token", [{"user_id": "u1", "device_token": "dt", "machine_id": "m1",
                       "name": "n", "email": "e"}],
     _qoder_headers_from_creds({"user_id": "u1", "device_token": "dt", "machine_id": "m1",
                                "name": "n", "email": "e"})),
    ("access_token", [{"user_id": "u2", "access_token": "at", "machine_id": "m2"}],
     _qoder_headers_from_creds({"user_id": "u2", "access_token": "at", "machine_id": "m2"})),
]

# ---- write ----------------------------------------------------------------
os.makedirs(OUT_DIR, exist_ok=True)
total = 0
for group, cases in CASES.items():
    out = []
    for case in cases:
        name, args, expected = case
        out.append({"name": name, "args": norm(args), "expected": norm(expected)})
        total += 1
    path = os.path.join(OUT_DIR, group + ".json")
    with open(path, "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False, indent=2)
    print("%s: %d cases -> %s" % (group, len(out), path))
print("TOTAL", total)
