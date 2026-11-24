# -*- coding: utf-8 -*-
"""
Record "golden" input->output pairs for protocol_adapter.py pure converters.

Usage:
    Y:/ApiRouteManeger/backend/venv/Scripts/python.exe -I record_protocol_golden.py

Design notes:
  * The source module is loaded with exec(open(...).read(), ns) because -I
    mode does not allow importing the local `app` package.
  * Many converters embed time.time() and uuid.uuid4() in their output
    (created timestamps, chatcmpl-/msg_/fc_ ids).  Golden files are only
    useful for byte-exact Go<->Python comparison if those values are
    deterministic, so we freeze time.time() to a constant and replace
    uuid.uuid4() with a monotonic, reproducible generator.  This does not
    change any conversion logic -- it only removes nondeterminism.
  * For every case we deep-copy the argument list BEFORE the call, since
    some converters mutate their `state` argument in place.
  * bytes output (gemini_tts_response_to_openai_audio) is recorded as
    {"bytes_base64": "..."} so it stays JSON-representable.
  * Output tuples are normalized to JSON arrays.
"""
import base64
import copy
import json
import os
import uuid as _real_uuid

SRC = r"Y:/ApiRouteManeger/backend/app/utils/protocol_adapter.py"
OUT_DIR = r"Y:/localrouter-go/testdata/protocol"

FROZEN_TS = 1700000000

EXPECTED_FUNCS = [
    "openai_to_claude",
    "openai_to_gemini",
    "claude_stream_chunk_to_openai",
    "gemini_stream_chunk_to_openai",
    "openai_response_to_openai",
    "claude_response_to_openai",
    "gemini_response_to_openai",
    "openai_to_claude_response",
    "openai_to_gemini_response",
    "convert_openai_stream_to_claude_chunks",
    "convert_openai_stream_to_gemini_chunks",
    "openai_image_to_gemini",
    "gemini_image_response_to_openai",
    "imagen_response_to_openai",
    "openai_tts_to_gemini",
    "gemini_tts_response_to_openai_audio",
    "openai_video_request",
    "video_request_to_gemini",
    "video_response_to_openai",
    "chat_to_responses_request",
    "responses_to_chat",
    "responses_request_to_chat",
    "chat_completion_to_response",
    "responses_stream_chunk_to_chat",
    "claude_request_to_chat",
    "gemini_request_to_chat",
]


# ---------------------------------------------------------------------------
# Load module into a namespace (-I cannot import the local app package)
# ---------------------------------------------------------------------------
ns = {"__name__": "protocol_adapter_golden"}
with open(SRC, "r", encoding="utf-8") as f:
    exec(f.read(), ns)

missing = [n for n in EXPECTED_FUNCS if not callable(ns.get(n))]
if missing:
    raise RuntimeError("missing functions in %s: %s" % (SRC, missing))


# ---------------------------------------------------------------------------
# Freeze nondeterministic sources
# ---------------------------------------------------------------------------
class _FrozenTime:
    @staticmethod
    def time():
        return FROZEN_TS


class _DeterministicUUID:
    _n = 0

    @classmethod
    def uuid4(cls):
        cls._n += 1
        return _real_uuid.UUID(int=cls._n)


ns["time"] = _FrozenTime
ns["uuid"] = _DeterministicUUID


# ---------------------------------------------------------------------------
# Helpers
# ---------------------------------------------------------------------------
def C(name, *args):
    """Build a (case_name, args_list) test case."""
    return name, list(args)


def normalize(obj):
    """Make any Python value JSON-serializable in a stable way."""
    if isinstance(obj, tuple):
        return [normalize(x) for x in obj]
    if isinstance(obj, list):
        return [normalize(x) for x in obj]
    if isinstance(obj, dict):
        return {k: normalize(v) for k, v in obj.items()}
    if isinstance(obj, bytes):
        return {"bytes_base64": base64.b64encode(obj).decode("ascii")}
    return obj


FN_SCHEMA = {
    "fn_gpt": {"name": "get_weather", "description": "Get the weather",
               "parameters": {"type": "object", "properties": {
                   "city": {"type": "string"}}, "required": ["city"]}},
    "fn_search": {"name": "search_web", "description": "Search the web",
                  "parameters": {"type": "object", "properties": {
                      "q": {"type": "string"}}}},
}

TOOL_CHAT = {"type": "function", "function": FN_SCHEMA["fn_gpt"]}
TOOL_WEB = {"type": "web_search", "name": "web_search"}
TOOL_CHOICE_AUTO = "auto"
TOOL_CHOICE_REQUIRED = "required"
TOOL_CHOICE_DICT = {"type": "function", "function": {"name": "get_weather"}}

IMG_DATA = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAAB"
IMG_URL = "https://example.com/cat.png"
AUDIO_DATA = "/////w=="


# ---------------------------------------------------------------------------
# Test cases, grouped by function.  3-8 scenarios per function.
# ---------------------------------------------------------------------------
CASES = {}

# 1. openai_to_claude -------------------------------------------------------
CASES["openai_to_claude"] = [
    C("minimal",
      {"model": "gpt-4o", "messages": [{"role": "user", "content": "Hello"}]}),
    C("multi_turn_with_system",
      {"model": "gpt-4o", "max_tokens": 1024, "temperature": 0.7, "top_p": 0.9,
       "messages": [
           {"role": "system", "content": "You are helpful."},
           {"role": "user", "content": "Hi"},
           {"role": "assistant", "content": "Hello!"},
           {"role": "user", "content": "How are you?"},
       ]}),
    C("tools_and_tool_choice",
      {"model": "gpt-4o",
       "messages": [{"role": "user", "content": "Weather in Beijing?"}],
       "tools": [TOOL_CHAT, TOOL_WEB],
       "tool_choice": TOOL_CHOICE_DICT}),
    C("tool_choice_required_none_auto",
      {"model": "gpt-4o", "messages": [{"role": "user", "content": "x"}],
       "tools": [TOOL_CHAT], "tool_choice": TOOL_CHOICE_REQUIRED}),
    C("assistant_tool_calls_and_tool_result",
      {"model": "gpt-4o", "messages": [
          {"role": "user", "content": "Weather?"},
          {"role": "assistant", "content": None,
           "tool_calls": [{"id": "call_1", "type": "function",
                           "function": {"name": "get_weather",
                                        "arguments": '{"city":"Beijing"}'}}]},
          {"role": "tool", "tool_call_id": "call_1", "content": "sunny"},
      ]}),
    C("multimodal_image_and_audio",
      {"model": "gpt-4o", "messages": [
          {"role": "user", "content": [
              {"type": "text", "text": "What is in this picture?"},
              {"type": "image_url", "image_url": {"url": IMG_DATA}},
              {"type": "image_url", "image_url": {"url": IMG_URL}},
              {"type": "input_audio", "input_audio": {"data": AUDIO_DATA, "format": "wav"}},
          ]},
      ]}),
    C("stream_empty_content_and_no_optional",
      {"model": "gpt-4o", "stream": True,
       "messages": [{"role": "user", "content": ""},
                    {"role": "user", "content": None}]}),
    C("web_search_options_only",
      {"model": "gpt-4o", "messages": [{"role": "user", "content": "news"}],
       "web_search_options": {}}),
]

# 2. openai_to_gemini -------------------------------------------------------
CASES["openai_to_gemini"] = [
    C("minimal",
      {"model": "gemini-2.0-flash", "messages": [{"role": "user", "content": "Hello"}]}),
    C("system_and_multi_turn",
      {"model": "gemini-2.0-flash", "max_tokens": 512, "temperature": 0.3, "top_p": 0.8,
       "messages": [
           {"role": "system", "content": "Be concise."},
           {"role": "user", "content": "Hi"},
           {"role": "assistant", "content": "Hello"},
           {"role": "user", "content": "Bye"},
       ]}),
    C("assistant_tool_calls_and_tool_result",
      {"model": "gemini-2.0-flash", "messages": [
          {"role": "user", "content": "Weather?"},
          {"role": "assistant", "content": "checking",
           "tool_calls": [{"id": "call_1", "type": "function",
                           "function": {"name": "get_weather", "arguments": '{"city":"Beijing"}'}}]},
          {"role": "tool", "name": "get_weather", "content": '{"temp": 25}'},
      ]}),
    C("tools_google_search_and_tool_choice",
      {"model": "gemini-2.0-flash",
       "messages": [{"role": "user", "content": "Search"}],
       "tools": [TOOL_CHAT, TOOL_WEB], "tool_choice": "required"}),
    C("multimodal_image_audio",
      {"model": "gemini-2.0-flash", "messages": [
          {"role": "user", "content": [
              {"type": "text", "text": "describe"},
              {"type": "image_url", "image_url": {"url": IMG_DATA}},
              {"type": "image_url", "image_url": {"url": IMG_URL}},
              {"type": "input_audio", "input_audio": {"data": AUDIO_DATA, "format": "mp3"}},
          ]},
      ]}),
    C("tool_choice_none",
      {"model": "gemini-2.0-flash", "messages": [{"role": "user", "content": "x"}],
       "tools": [TOOL_CHAT], "tool_choice": "none"}),
    C("empty_content_boundary",
      {"model": "gemini-2.0-flash",
       "messages": [{"role": "user", "content": ""}, {"role": "system", "content": ""}]}),
]

# 3. claude_stream_chunk_to_openai -----------------------------------------
CASES["claude_stream_chunk_to_openai"] = [
    C("content_delta_text",
      {"type": "content_block_delta", "delta": {"type": "text_delta", "text": "Hello"}},
      "claude-3", "chatcmpl-stream-1"),
    C("content_delta_empty",
      {"type": "content_block_delta", "delta": {"type": "text_delta", "text": ""}},
      "claude-3", "chatcmpl-stream-1"),
    C("message_stop",
      {"type": "message_stop"}, "claude-3", "chatcmpl-stream-1"),
    C("message_start_unknown",
      {"type": "message_start", "message": {"id": "msg_1"}}, "claude-3", "chatcmpl-stream-1"),
    C("input_json_delta_unknown",
      {"type": "content_block_delta", "delta": {"type": "input_json_delta", "partial_json": "{"}},
      "claude-3", "chatcmpl-stream-1"),
]

# 4. gemini_stream_chunk_to_openai -----------------------------------------
CASES["gemini_stream_chunk_to_openai"] = [
    C("text_part",
      {"candidates": [{"content": {"parts": [{"text": "Hello"}]}}]},
      "gemini-2.0-flash", "chatcmpl-stream-1"),
    C("finish_reason_stop",
      {"candidates": [{"content": {"parts": []}, "finishReason": "STOP"}]},
      "gemini-2.0-flash", "chatcmpl-stream-1"),
    C("no_candidates",
      {}, "gemini-2.0-flash", "chatcmpl-stream-1"),
    C("inline_image_part",
      {"candidates": [{"content": {"parts": [
          {"inlineData": {"mimeType": "image/png", "data": "YWJj"}}]}}]},
      "gemini-2.0-flash", "chatcmpl-stream-1"),
    C("max_tokens_finish",
      {"candidates": [{"content": {"parts": []}, "finishReason": "MAX_TOKENS"}]},
      "gemini-2.0-flash", "chatcmpl-stream-1"),
    C("empty_parts_no_finish",
      {"candidates": [{"content": {"parts": []}}]},
      "gemini-2.0-flash", "chatcmpl-stream-1"),
]

# 5. openai_response_to_openai ---------------------------------------------
CASES["openai_response_to_openai"] = [
    C("simple_passthrough",
      {"id": "chatcmpl-1", "object": "chat.completion", "model": "gpt-4o",
       "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hi"},
                    "finish_reason": "stop"}]}, "gpt-4o"),
    C("with_tool_calls",
      {"id": "chatcmpl-2", "choices": [{"index": 0, "message": {
          "role": "assistant", "content": None,
          "tool_calls": [{"id": "call_1", "type": "function",
                          "function": {"name": "get_weather", "arguments": "{}"}}]},
          "finish_reason": "tool_calls"}]}, "gpt-4o"),
    C("empty_dict", {}, "gpt-4o"),
    C("nested_structure",
      {"id": "chatcmpl-3", "metadata": {"a": [1, 2, {"b": None}]}, "choices": []}, "gpt-4o"),
]

# 6. claude_response_to_openai ---------------------------------------------
CASES["claude_response_to_openai"] = [
    C("simple_text",
      {"id": "msg_1", "content": [{"type": "text", "text": "Hello"}],
       "stop_reason": "end_turn", "usage": {"input_tokens": 10, "output_tokens": 5}},
      "claude-3"),
    C("multiple_text_blocks",
      {"content": [{"type": "text", "text": "A"}, {"type": "text", "text": "B"}]}, "claude-3"),
    C("image_blocks",
      {"content": [
          {"type": "text", "text": "look"},
          {"type": "image", "source": {"type": "base64", "media_type": "image/jpeg", "data": "YWJj"}},
          {"type": "image", "source": {"type": "url", "url": IMG_URL}},
      ]}, "claude-3"),
    C("tool_use",
      {"content": [
          {"type": "text", "text": "calling"},
          {"type": "tool_use", "id": "toolu_1", "name": "get_weather",
           "input": {"city": "Beijing"}},
      ], "stop_reason": "tool_use"}, "claude-3"),
    C("tool_use_string_args",
      {"content": [{"type": "tool_use", "id": "toolu_2", "name": "f", "input": '{"a":1}'}]},
      "claude-3"),
    C("max_tokens_finish",
      {"content": [{"type": "text", "text": "truncated"}], "stop_reason": "max_tokens",
       "usage": {"input_tokens": 100, "output_tokens": 200}}, "claude-3"),
    C("empty_content", {"content": []}, "claude-3"),
]

# 7. gemini_response_to_openai ---------------------------------------------
CASES["gemini_response_to_openai"] = [
    C("simple_text",
      {"candidates": [{"content": {"parts": [{"text": "Hello"}]}, "finishReason": "STOP"}],
       "usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 5, "totalTokenCount": 15}},
      "gemini-2.0-flash"),
    C("inline_image",
      {"candidates": [{"content": {"parts": [
          {"inlineData": {"mimeType": "image/png", "data": "YWJj"}}]}, "finishReason": "STOP"}]},
      "gemini-2.0-flash"),
    C("function_call",
      {"candidates": [{"content": {"parts": [
          {"functionCall": {"name": "get_weather", "args": {"city": "Beijing"}}}]},
          "finishReason": "FUNCTION_CALL"}]}, "gemini-2.0-flash"),
    C("max_tokens_finish",
      {"candidates": [{"content": {"parts": [{"text": "trunc"}]}, "finishReason": "MAX_TOKENS"}]},
      "gemini-2.0-flash"),
    C("no_candidates", {}, "gemini-2.0-flash"),
    C("function_call_string_args",
      {"candidates": [{"content": {"parts": [
          {"function_call": {"name": "f", "args": '{"x":1}'}}]}}]}, "gemini-2.0-flash"),
]

# 8. openai_to_claude_response ---------------------------------------------
CASES["openai_to_claude_response"] = [
    C("simple_text",
      {"id": "chatcmpl-1", "model": "gpt-4o",
       "choices": [{"index": 0, "message": {"role": "assistant", "content": "Hello"},
                    "finish_reason": "stop"}],
       "usage": {"prompt_tokens": 10, "completion_tokens": 5}}),
    C("image_content_array",
      {"choices": [{"message": {"role": "assistant", "content": [
          {"type": "text", "text": "look"},
          {"type": "image_url", "image_url": {"url": IMG_DATA}},
          {"type": "image_url", "image_url": {"url": IMG_URL}},
      ]}}]}),
    C("tool_calls",
      {"choices": [{"message": {"role": "assistant", "content": None, "tool_calls": [
          {"id": "call_1", "type": "function",
           "function": {"name": "get_weather", "arguments": '{"city":"Beijing"}'}}]},
          "finish_reason": "tool_calls"}]}),
    C("length_finish",
      {"choices": [{"message": {"role": "assistant", "content": "trunc"},
                    "finish_reason": "length"}]}),
    C("empty_content", {"choices": [{"message": {"role": "assistant", "content": ""}}]}),
    C("no_choices", {}),
]

# 9. openai_to_gemini_response ---------------------------------------------
CASES["openai_to_gemini_response"] = [
    C("simple_text",
      {"choices": [{"message": {"role": "assistant", "content": "Hello"},
                    "finish_reason": "stop"}],
       "usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}}),
    C("image_data_url",
      {"choices": [{"message": {"role": "assistant", "content": [
          {"type": "text", "text": "look"},
          {"type": "image_url", "image_url": {"url": IMG_DATA}}]}}]}),
    C("tool_calls",
      {"choices": [{"message": {"role": "assistant", "content": None, "tool_calls": [
          {"id": "call_1", "type": "function",
           "function": {"name": "get_weather", "arguments": '{"city":"Beijing"}'}}]},
          "finish_reason": "tool_calls"}]}),
    C("length_finish",
      {"choices": [{"message": {"role": "assistant", "content": "trunc"},
                    "finish_reason": "length"}]}),
    C("empty_content", {"choices": [{"message": {"role": "assistant", "content": ""}}]}),
    C("no_choices", {}),
]

# 10. convert_openai_stream_to_claude_chunks -------------------------------
CASES["convert_openai_stream_to_claude_chunks"] = [
    C("content_delta",
      {"choices": [{"delta": {"content": "Hello"}, "finish_reason": None}]},
      "msg_1", {}),
    C("tool_call_delta_first_chunk",
      {"choices": [{"delta": {"tool_calls": [
          {"index": 0, "id": "call_1", "type": "function",
           "function": {"name": "get_weather", "arguments": '{"city":'}}]},
          "finish_reason": None}]}, "msg_1", {}),
    C("finish_stop_no_tools",
      {"choices": [{"delta": {}, "finish_reason": "stop"}]}, "msg_1", {}),
    C("finish_tool_calls_with_pending_state",
      {"choices": [{"delta": {}, "finish_reason": "tool_calls"}]}, "msg_1",
      {"_claude_tool_blocks": {0: {"block_index": 0, "started": True}},
       "_claude_next_index": [1]}),
    C("empty_choices", {"choices": []}, "msg_1", {}),
    C("combined_content_and_tool_delta",
      {"choices": [{"delta": {"content": "thinking",
                              "tool_calls": [
          {"index": 1, "id": "call_2", "type": "function",
           "function": {"name": "search", "arguments": '{"q":"x"}'}}]},
          "finish_reason": None}]}, "msg_1", {}),
]

# 11. convert_openai_stream_to_gemini_chunks -------------------------------
CASES["convert_openai_stream_to_gemini_chunks"] = [
    C("content_delta",
      {"choices": [{"delta": {"content": "Hello"}, "finish_reason": None}]}, {}),
    C("tool_call_delta_then_finish",
      {"choices": [{"delta": {"tool_calls": [
          {"index": 0, "id": "call_1", "type": "function",
           "function": {"name": "get_weather", "arguments": '{"city":"Beijing"}'}}]},
          "finish_reason": "tool_calls"}]}, {}),
    C("finish_no_pending",
      {"choices": [{"delta": {}, "finish_reason": "stop"}]}, {}),
    C("pending_state_then_finish",
      {"choices": [{"delta": {}, "finish_reason": "stop"}]},
      {"_gemini_tool_calls": {0: {"id": "call_1", "name": "get_weather",
                                  "arguments": '{"city":"Shanghai"}'}}}),
    C("empty_choices", {"choices": []}, {}),
]

# 12. openai_image_to_gemini -----------------------------------------------
CASES["openai_image_to_gemini"] = [
    C("gemini_simple",
      {"model": "gemini-2.0-flash-preview-image-generation", "prompt": "a cat"}),
    C("gemini_candidate_count",
      {"model": "gemini-2.0-flash-preview-image-generation", "prompt": "a dog", "n": 3}),
    C("imagen_predict",
      {"model": "imagen-3.0-generate-002", "prompt": "a bird", "n": 2, "size": "512x512"}),
    C("imagen_invalid_size",
      {"model": "imagen-3.0", "prompt": "x", "size": "huge"}),
    C("empty_model_default_size", {"prompt": "x"}),
]

# 13. gemini_image_response_to_openai --------------------------------------
CASES["gemini_image_response_to_openai"] = [
    C("candidates_inline_data",
      {"candidates": [{"content": {"parts": [
          {"inlineData": {"mimeType": "image/png", "data": "YWJj"}}]}}]},
      "gemini-2.0-flash", "a cat"),
    C("multiple_inline_data",
      {"candidates": [{"content": {"parts": [
          {"inlineData": {"mimeType": "image/png", "data": "YWJj"}},
          {"inlineData": {"data": "ZGVm"}}]}}]}, "gemini-2.0-flash", " cats "),
    C("predictions",
      {"predictions": [{"bytesBase64Encoded": "YWJj"},
                       {"bytesBase64Encoded": ""}]}, "imagen-3.0", "a dog"),
    C("no_images", {"candidates": [{"content": {"parts": [{"text": "no"}]}}]},
      "gemini-2.0-flash", "x"),
    C("empty_data_with_prompt", {}, "gemini-2.0-flash", ""),
]

# 14. imagen_response_to_openai --------------------------------------------
CASES["imagen_response_to_openai"] = [
    C("predictions",
      {"predictions": [{"bytesBase64Encoded": "YWJj"}]}, "imagen-3.0"),
    C("candidates",
      {"candidates": [{"content": {"parts": [
          {"inlineData": {"mimeType": "image/jpeg", "data": "ZGVm"}}]}}]}, "imagen-3.0"),
    C("empty", {}, "imagen-3.0"),
]

# 15. openai_tts_to_gemini -------------------------------------------------
CASES["openai_tts_to_gemini"] = [
    C("minimal", {"model": "gemini-2.5-flash-preview-tts", "input": "Hello", "voice": "Kore"}),
    C("string_speed", {"model": "gemini-2.5-flash-preview-tts", "input": "Hi",
                       "voice": "Aoede", "speed": "1.5"}),
    C("numeric_speed", {"model": "gemini-2.5-flash-preview-tts", "input": "Hi",
                        "voice": "Kore", "speed": 0.8}),
    C("empty_input", {"model": "gemini-2.5-flash-preview-tts"}),
    C("custom_voice", {"model": "gemini-2.5", "input": "test", "voice": "Charon", "speed": 2}),
]

# 16. gemini_tts_response_to_openai_audio ----------------------------------
CASES["gemini_tts_response_to_openai_audio"] = [
    C("inline_data_valid",
      {"candidates": [{"content": {"parts": [
          {"inlineData": {"mimeType": "audio/pcm", "data": "SGVsbG8gV29ybGQ="}}]}}]}),
    C("no_candidates", {}),
    C("no_inline_data", {"candidates": [{"content": {"parts": [{"text": "x"}]}}]}),
    C("inline_data_empty",
      {"candidates": [{"content": {"parts": [{"inlineData": {"data": ""}}]}}]}),
    C("second_part_inline",
      {"candidates": [{"content": {"parts": [
          {"text": "x"}, {"inlineData": {"data": "AQID"}}]}}]}),
]

# 17. openai_video_request -------------------------------------------------
CASES["openai_video_request"] = [
    C("minimal", {"model": "veo-2", "prompt": "a cat"}),
    C("all_fields",
      {"model": "veo-2", "prompt": "a cat", "image": IMG_URL, "images": [IMG_URL],
       "mode": "i2v", "n": 2, "size": "1280x720", "num_frames": 61,
       "frame_rate": 30, "seed": 42, "negative_prompt": "blurry",
       "extra_body": {"foo": "bar"}}),
    C("init_image_alias", {"model": "veo-2", "prompt": "x", "init_image": IMG_URL}),
    C("images_only", {"model": "veo-2", "prompt": "x", "images": [IMG_URL, IMG_URL]}),
    C("null_seed", {"model": "veo-2", "prompt": "x", "seed": None}),
]

# 18. video_request_to_gemini ----------------------------------------------
CASES["video_request_to_gemini"] = [
    C("prompt_only", {"prompt": "a cat"}),
    C("gcs_image",
      {"prompt": "a cat", "image": "gs://bucket/img.png", "num_frames": 121, "n": 2, "seed": 7}),
    C("base64_image", {"prompt": "a cat", "image": IMG_DATA}),
    C("num_frames_no_seed", {"prompt": "x", "num_frames": 61, "n": 3}),
    C("empty", {}),
]

# 19. video_response_to_openai ---------------------------------------------
CASES["video_response_to_openai"] = [
    C("agnes_task_id",
      {"task_id": "task-1", "status": "queued", "created": 1700000000}, ""),
    C("agnes_id_completed",
      {"id": "abc", "status": "completed", "url": IMG_URL, "created": 123}, ""),
    C("veo_done", {"name": "projects/p/locations/l/operations/op-1", "done": True}, ""),
    C("veo_in_progress", {"name": "op-2", "done": False}, ""),
    C("unknown_with_task_id", {"raw": {"foo": 1}}, "task-9"),
    C("unknown_no_task_id", {"raw": {"foo": 1}}, ""),
]

# 20. chat_to_responses_request --------------------------------------------
CASES["chat_to_responses_request"] = [
    C("minimal", {"model": "gpt-4o", "messages": [{"role": "user", "content": "Hello"}]},
      "gpt-4o"),
    C("system_and_multi_turn",
      {"model": "gpt-4o", "temperature": 0.5, "top_p": 0.9, "stream": True,
       "messages": [
           {"role": "system", "content": "Be brief."},
           {"role": "user", "content": "Hi"},
           {"role": "assistant", "content": "Hello"},
           {"role": "user", "content": "Bye"},
       ]}, "gpt-4o"),
    C("assistant_tool_calls_and_tool_result",
      {"model": "gpt-4o", "messages": [
          {"role": "user", "content": "Weather?"},
          {"role": "assistant", "content": None,
           "tool_calls": [{"id": "call_1", "type": "function",
                           "function": {"name": "get_weather",
                                        "arguments": {"city": "Beijing"}}}]},
          {"role": "tool", "tool_call_id": "call_1", "content": "sunny"},
      ]}, "gpt-4o"),
    C("tools_tool_choice_web_search",
      {"model": "gpt-4o", "messages": [{"role": "user", "content": "x"}],
       "tools": [TOOL_CHAT, TOOL_WEB], "tool_choice": TOOL_CHOICE_AUTO}, "gpt-4o"),
    C("multimodal_image_detail_and_audio",
      {"model": "gpt-4o", "messages": [
          {"role": "user", "content": [
              {"type": "text", "text": "look"},
              {"type": "image_url", "image_url": {"url": IMG_URL, "detail": "high"}},
              {"type": "input_audio", "input_audio": {"data": AUDIO_DATA, "format": "wav"}},
          ]},
      ]}, "gpt-4o"),
    C("empty_messages", {"model": "gpt-4o", "messages": []}, "gpt-4o"),
]

# 21. responses_to_chat ----------------------------------------------------
CASES["responses_to_chat"] = [
    C("simple_text",
      {"id": "resp_1", "output": [{"type": "message", "content": [
          {"type": "output_text", "text": "Hello"}]}],
       "usage": {"input_tokens": 10, "output_tokens": 5}}, "gpt-4o"),
    C("function_call",
      {"output": [{"type": "function_call", "call_id": "call_1",
                   "name": "get_weather", "arguments": {"city": "Beijing"}}]},
      "gpt-4o"),
    C("output_image",
      {"output": [{"type": "message", "content": [
          {"type": "output_image", "image_url": IMG_URL}]}]}, "gpt-4o"),
    C("usage_total_tokens",
      {"output": [], "usage": {"input_tokens": 3, "output_tokens": 4, "total_tokens": 99}},
      "gpt-4o"),
    C("text_and_function_call",
      {"output": [
          {"type": "message", "content": [{"type": "output_text", "text": "calling"}]},
          {"type": "function_call", "call_id": "call_2", "name": "search",
           "arguments": '{"q":"x"}'},
      ]}, "gpt-4o"),
    C("empty_output", {}, "gpt-4o"),
]

# 22. responses_request_to_chat --------------------------------------------
CASES["responses_request_to_chat"] = [
    C("minimal_string_input", {"model": "gpt-4o", "input": "Hello"}),
    C("instructions_and_message_items",
      {"model": "gpt-4o", "instructions": "Be brief.",
       "input": [{"role": "user", "content": [{"type": "input_text", "text": "Hi"}]},
                 {"role": "assistant", "content": "Hello"}]}),
    C("function_call_and_output_items",
      {"model": "gpt-4o", "input": [
          {"type": "function_call", "call_id": "call_1", "name": "get_weather",
           "arguments": {"city": "Beijing"}},
          {"type": "function_call_output", "call_id": "call_1", "output": {"temp": 25}},
      ]}),
    C("tools_web_search_tool_choice",
      {"model": "gpt-4o", "input": "x",
       "tools": [{"type": "function", "name": "f", "parameters": {"type": "object"}},
                 {"type": "web_search"}],
       "tool_choice": "required"}),
    C("reasoning_dropped",
      {"model": "gpt-4o", "input": [
          {"type": "reasoning", "summary": ["x"]},
          {"role": "user", "content": "after"}]}),
    C("multimodal_content",
      {"model": "gpt-4o", "input": [{"role": "user", "content": [
          {"type": "input_text", "text": "look"},
          {"type": "input_image", "image_url": IMG_URL, "detail": "high"},
          {"type": "input_audio", "data": AUDIO_DATA, "format": "wav"},
          {"type": "input_file", "file_id": "file-1"},
      ]}]}),
    C("passthrough_and_extras",
      {"model": "gpt-4o", "input": "x", "max_output_tokens": 100,
       "temperature": 0.2, "top_p": 0.8, "seed": 1, "stream": True,
       "reasoning": {"effort": "high"},
       "text": {"format": {"type": "json_schema", "name": "x"}},
       "_direct_provider_id": "prov-1"}),
    C("empty_input", {"model": "gpt-4o"}),
]

# 23. chat_completion_to_response ------------------------------------------
CASES["chat_completion_to_response"] = [
    C("simple_text",
      {"choices": [{"message": {"role": "assistant", "content": "Hello"},
                    "finish_reason": "stop"}], "created": 1700000000}, "gpt-4o"),
    C("tool_calls",
      {"choices": [{"message": {"role": "assistant", "content": None, "tool_calls": [
          {"id": "call_1", "type": "function",
           "function": {"name": "get_weather", "arguments": '{"city":"Beijing"}'}}]},
          "finish_reason": "tool_calls"}]}, "gpt-4o"),
    C("length_incomplete",
      {"choices": [{"message": {"role": "assistant", "content": "trunc"},
                    "finish_reason": "length"}]}, "gpt-4o"),
    C("usage_with_details",
      {"choices": [{"message": {"role": "assistant", "content": "Hi"},
                    "finish_reason": "stop"}],
       "usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15,
                 "prompt_tokens_details": {"cached_tokens": 3},
                 "completion_tokens_details": {"reasoning_tokens": 2}}},
      "gpt-4o"),
    C("all_optional_params",
      {"choices": [{"message": {"role": "assistant", "content": "Hi"},
                    "finish_reason": "stop"}]}, "gpt-4o",
      "resp_custom", "Be brief.", 200),
    C("empty_choices", {}, "gpt-4o"),
    C("content_filter",
      {"choices": [{"message": {"role": "assistant", "content": "x"},
                    "finish_reason": "content_filter"}]}, "gpt-4o"),
]

# 24. responses_stream_chunk_to_chat ---------------------------------------
CASES["responses_stream_chunk_to_chat"] = [
    C("output_text_delta",
      {"type": "response.output_text.delta", "delta": "Hello"}, "gpt-4o", "chatcmpl-1"),
    C("response_completed",
      {"type": "response.completed"}, "gpt-4o", "chatcmpl-1"),
    C("unknown_type", {"type": "response.output_text.done", "text": "Hello"},
      "gpt-4o", "chatcmpl-1"),
    C("empty_delta", {"type": "response.output_text.delta", "delta": ""},
      "gpt-4o", "chatcmpl-1"),
]

# 25. claude_request_to_chat -----------------------------------------------
CASES["claude_request_to_chat"] = [
    C("minimal",
      {"model": "claude-3-5-sonnet", "max_tokens": 1024,
       "messages": [{"role": "user", "content": "Hello"}]}),
    C("system_string_and_multi_turn",
      {"model": "claude-3-5-sonnet", "max_tokens": 100, "temperature": 0.4, "top_p": 0.9,
       "top_k": 5, "stop_sequences": ["END"],
       "system": "Be helpful.",
       "messages": [
           {"role": "user", "content": "Hi"},
           {"role": "assistant", "content": "Hello"},
           {"role": "user", "content": "Bye"},
       ]}),
    C("system_block_list",
      {"model": "claude-3", "max_tokens": 50,
       "system": [{"type": "text", "text": "A"}, {"type": "text", "text": "B"}],
       "messages": [{"role": "user", "content": "x"}]}),
    C("tools_and_tool_choice",
      {"model": "claude-3", "max_tokens": 50,
       "messages": [{"role": "user", "content": "x"}],
       "tools": [{"name": "get_weather", "description": "Get weather",
                  "input_schema": {"type": "object", "properties": {"city": {"type": "string"}}}}],
       "tool_choice": {"type": "any"}}),
    C("web_search_tool",
      {"model": "claude-3", "max_tokens": 50,
       "messages": [{"role": "user", "content": "news"}],
       "tools": [{"type": "web_search_20250305", "name": "web_search"}]}),
    C("multimodal_and_tool_blocks",
      {"model": "claude-3", "max_tokens": 50,
       "messages": [{"role": "user", "content": [
           {"type": "text", "text": "look"},
           {"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "YWJj"}},
           {"type": "image", "source": {"type": "url", "url": IMG_URL}},
           {"type": "tool_result", "content": [{"type": "text", "text": "ok"}]},
       ]},
           {"role": "assistant", "content": [
               {"type": "tool_use", "name": "f", "input": {"a": 1}}]}]}),
    C("tool_choice_variants",
      {"model": "claude-3", "max_tokens": 50,
       "messages": [{"role": "user", "content": "x"}],
       "tools": [{"name": "f", "input_schema": {"type": "object"}}],
       "tool_choice": {"type": "tool", "name": "f"}}),
    C("empty_messages", {"model": "claude-3", "max_tokens": 10, "messages": []}),
]

# 26. gemini_request_to_chat -----------------------------------------------
CASES["gemini_request_to_chat"] = [
    C("minimal",
      {"contents": [{"role": "user", "parts": [{"text": "Hello"}]}]}, "gemini-2.0-flash"),
    C("system_instruction_and_multi_turn",
      {"systemInstruction": {"parts": [{"text": "Be brief."}]},
       "contents": [
           {"role": "user", "parts": [{"text": "Hi"}]},
           {"role": "model", "parts": [{"text": "Hello"}]},
           {"role": "user", "parts": [{"text": "Bye"}]},
       ],
       "generationConfig": {"temperature": 0.3, "topP": 0.8, "topK": 5,
                            "maxOutputTokens": 100, "stopSequences": ["END"]}},
      "gemini-2.0-flash"),
    C("function_declarations_and_tool_config_any",
      {"contents": [{"role": "user", "parts": [{"text": "x"}]}],
       "tools": [{"functionDeclarations": [
           {"name": "get_weather", "description": "Get weather",
            "parameters": {"type": "object", "properties": {"city": {"type": "string"}}}}]}],
       "toolConfig": {"functionCallingConfig": {"mode": "ANY"}}}, "gemini-2.0-flash"),
    C("google_search_tool_config_none",
      {"contents": [{"role": "user", "parts": [{"text": "news"}]}],
       "tools": [{"google_search": {}}],
       "toolConfig": {"functionCallingConfig": {"mode": "NONE"}}}, "gemini-2.0-flash"),
    C("multimodal_inline_and_file_data",
      {"contents": [{"role": "user", "parts": [
          {"text": "look"},
          {"inlineData": {"mimeType": "image/png", "data": "YWJj"}},
          {"inline_data": {"mime_type": "audio/wav", "data": AUDIO_DATA}},
          {"fileData": {"fileUri": "gs://bucket/img.png"}},
      ]}]}, "gemini-2.0-flash"),
    C("snake_case_variants",
      {"system_instruction": {"parts": [{"text": "sys"}]},
       "contents": [{"role": "user", "parts": [{"text": "x"}]}],
       "generation_config": {"topP": 0.5, "maxOutputTokens": 20},
       "tools": [{"function_declarations": [{"name": "f", "parameters": {"type": "object"}}]}],
       "tool_config": {"function_calling_config": {"mode": "AUTO"}}}, "gemini-2.0-flash"),
    C("empty_contents", {"contents": []}, "gemini-2.0-flash"),
]


# ---------------------------------------------------------------------------
# Record
# ---------------------------------------------------------------------------
def main():
    os.makedirs(OUT_DIR, exist_ok=True)
    total = 0
    per_func = {}
    problems = []

    for fname in EXPECTED_FUNCS:
        cases = CASES.get(fname, [])
        if not cases:
            problems.append("%s: no cases defined" % fname)
            continue
        fn = ns[fname]
        records = []
        for case_name, args in cases:
            try:
                recorded_input = normalize(copy.deepcopy(args))
                output = fn(*copy.deepcopy(args))
                records.append({
                    "function": fname,
                    "case_name": case_name,
                    "input": recorded_input,
                    "output": normalize(output),
                })
            except Exception as exc:  # never record an exception as output
                problems.append("%s/%s: %s: %s" % (
                    fname, case_name, type(exc).__name__, exc))
                raise
        path = os.path.join(OUT_DIR, fname + ".json")
        with open(path, "w", encoding="utf-8") as f:
            json.dump(records, f, ensure_ascii=False, indent=2)
            f.write("\n")
        per_func[fname] = len(records)
        total += len(records)

    print("Recorded %d functions, %d cases total -> %s" % (len(per_func), total, OUT_DIR))
    for fname, n in per_func.items():
        print("  %-45s %d" % (fname, n))
    if problems:
        print("PROBLEMS:")
        for p in problems:
            print("  " + p)
    else:
        print("No problems.")


if __name__ == "__main__":
    main()
