# -*- coding: utf-8 -*-
"""Generate internal/providers/zcode/system_blocks.go from recorded JSON.

Ensures the 3 official system blocks are byte-identical to the Python source
without hand-copying ~7KB of text.
"""
import json
import os

SRC = r"Y:/localrouter-go/testdata/zcode/system_blocks.json"
OUT = r"Y:/localrouter-go/internal/providers/zcode/system_blocks.go"

raw = open(SRC, "r", encoding="utf-8", newline="").read()
# 用 JSON 字符串转义生成 Go 解释型字符串字面量：JSON 的 \" \\ \n \t \uXXXX
# 都是合法 Go 转义；ensure_ascii=True 把非 ASCII 转成 \u，Go 也支持。
go_literal = json.dumps(raw, ensure_ascii=True)

content = (
    "// Code generated from Python zcode_system.SYSTEM_BLOCKS_JSON. DO NOT EDIT.\n"
    "package zcode\n\n"
    "// systemBlocksJSON 是 ZCode 官方客户端的 3 段身份 system（WAF 要求恰好 3 块）。\n"
    "const systemBlocksJSON = " + go_literal + "\n"
)
os.makedirs(os.path.dirname(OUT), exist_ok=True)
with open(OUT, "w", encoding="utf-8", newline="\n") as f:
    f.write(content)
print("wrote", OUT, len(content), "bytes")
