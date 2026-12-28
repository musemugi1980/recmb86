#!/usr/bin/env python3
# SPDX-License-Identifier: MIT
# 組み立て済みバイナリから Go の埋め込みファイル
# (internal/mb86/body_gen.go) を作る。px4_drv の
# tools/fr30/gen_dt295_program.py と同じ流儀。
# 使い方: gen_body.py <fz_body> <fz_stub> <fz配置> <dt295_body> <dt295_stub> <xz_body> <torne_body>
import sys

sys.stdout.reconfigure(encoding="utf-8", newline="\n")

fz_body = open(sys.argv[1], "rb").read()
fz_stub = open(sys.argv[2], "rb").read()
fz_base = int(sys.argv[3], 0)
dt295_body = open(sys.argv[4], "rb").read()
dt295_stub = open(sys.argv[5], "rb").read()
xz_body = open(sys.argv[6], "rb").read()
torne_body = open(sys.argv[7], "rb").read()
assert len(fz_body) % 4 == 0 and 0 < len(fz_body) <= 2236, len(fz_body)
assert len(fz_stub) == 6, len(fz_stub)
assert len(dt295_body) % 4 == 0 and 0 < len(dt295_body) <= 512, len(dt295_body)
assert len(dt295_stub) == 8, len(dt295_stub)
# XZ の本体は郵便受け (配置 +0x180) の手前に収まること
assert len(xz_body) % 4 == 0 and 0 < len(xz_body) < 0x180, len(xz_body)
# torne の本体も郵便受け (配置 +0x180) の手前に収まること
assert len(torne_body) % 4 == 0 and 0 < len(torne_body) < 0x180, len(torne_body)


def emit(name, data):
    print("var %s = []byte{" % name)
    for i in range(0, len(data), 12):
        print("\t" + ", ".join("0x%02x" % b for b in data[i:i + 12]) + ",")
    print("}")
    print("")


print("// SPDX-License-Identifier: MIT")
print("// Copyright (c) 2026 musemugi1980")
print("")
print("package mb86")
print("")
print("// このファイルは tools/build_body.sh が生成する。手で編集しないこと。")
print("// body は internal/mb86/body/*.s を fr30-elf ツールチェーンで")
print("// 組み立てた機械語 (自作のプログラム)。")
print("")
print("const FZDefaultBodyAddr = 0x%x" % fz_base)
print("")
emit("fzBody", fz_body)
emit("fzStub", fz_stub)
emit("dt295Body", dt295_body)
emit("dt295Stub", dt295_stub)
emit("xzBody", xz_body)
emit("torneBody", torne_body)
