# -*- coding: utf-8 -*-
"""生成 ZCode enc:v1 跨语言测试样本（供 internal/crypto/zcode_blob_test.go 使用）。

Usage:
    & "Y:/ApiRouteManeger/backend/venv/Scripts/python.exe" "Y:/localrouter-go/scripts/_gen_zcode_blob.py"

使用固定 secret=unit-test-secret / 固定 IV 加密明文 jwt-token，
输出的密文硬编码在 Go 测试中，用来验证 Go 解密与 Python cryptography AESGCM 互通。
"""
import base64
import hashlib

from cryptography.hazmat.primitives.ciphers.aead import AESGCM

secret = 'unit-test-secret'
iv = bytes(range(12))
key = hashlib.sha256(secret.encode()).digest()
ct = AESGCM(key).encrypt(iv, b'jwt-token', None)
enc = 'enc:v1:%s.%s.%s' % (
    base64.urlsafe_b64encode(iv).decode().rstrip('='),
    base64.urlsafe_b64encode(ct[-16:]).decode().rstrip('='),
    base64.urlsafe_b64encode(ct[:-16]).decode().rstrip('='),
)
print(enc)
