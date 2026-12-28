#!/bin/sh
# SPDX-License-Identifier: MIT
# 機材内プログラム (body) とフックスタブを組み立て、
# internal/mb86/body_gen.go を生成する。
# 使い方: tools/build_body.sh [FZ の配置アドレス] (既定 0xEB000)
# DT295 側の配置 (0xE1000) は固定。
set -eu
cd "$(dirname "$0")/.."

FZBASE="${1:-0xEB000}"
TC="tools/build-fr30"
AS="$TC/gas/as-new"
LD="$TC/ld/ld-new"
OBJCOPY="$TC/binutils/objcopy"
OBJDUMP="$TC/binutils/objdump"
for t in "$AS" "$LD" "$OBJCOPY"; do
    if [ ! -x "$t" ]; then
        echo "ツールチェーンが未ビルド: $t" >&2
        exit 1
    fi
done

WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

build() { # $1=ソース $2=配置 $3=接頭辞 $4=defsym(任意)
    if [ -n "${4:-}" ]; then
        "$AS" --defsym "$4" -o "$WORK/$3.o" "$1"
    else
        "$AS" -o "$WORK/$3.o" "$1"
    fi
    "$LD" -Ttext="$2" -o "$WORK/$3.elf" "$WORK/$3.o" 2>/dev/null
    "$OBJCOPY" -O binary "$WORK/$3.elf" "$WORK/$3.bin"
    if [ -x "$OBJDUMP" ]; then
        "$OBJDUMP" -d "$WORK/$3.elf" > "internal/mb86/body/$3.lst"
    fi
}

# FZ: body (内部は相対分岐のみ) とスタブ (ジャンプ先 = 配置)
build internal/mb86/body/fz_body.s "$FZBASE" fz_body
build internal/mb86/body/fz_stub.s 0xE9A74 fz_stub "BODY=$FZBASE"

# DT295: body (配置 0xE1000 固定) とスタブ (既知バイトとの照合用)
build internal/mb86/body/dt295_body.s 0xE1000 dt295_body
build internal/mb86/body/dt295_stub.s 0xEA6FC dt295_stub

# XZ: body (配置 0xE1000 固定、郵便受け 0xE1180 の手前まで)
build internal/mb86/body/xz_body.s 0xE1000 xz_body

# torne: body (配置 0xE1000 固定、郵便受け 0xE1180 の手前まで)
build internal/mb86/body/torne_body.s 0xE1000 torne_body

# DT295 スタブが px4_drv の program_hook と一致することを確認する
python3 -c 'import sys; sys.stdout.buffer.write(bytes([0x9f,0x8c,0x00,0x0e,0x10,0x00,0x97,0x0c]))' > "$WORK/dt295_stub_want.bin"
if ! cmp -s "$WORK/dt295_stub.bin" "$WORK/dt295_stub_want.bin"; then
    echo "DT295 スタブが既知のフックバイトと一致しない" >&2
    exit 1
fi

python3 tools/gen_body.py \
    "$WORK/fz_body.bin" "$WORK/fz_stub.bin" "$FZBASE" \
    "$WORK/dt295_body.bin" "$WORK/dt295_stub.bin" \
    "$WORK/xz_body.bin" \
    "$WORK/torne_body.bin" \
    > internal/mb86/body_gen.go
echo "fz body $(wc -c < "$WORK/fz_body.bin") バイト (配置 $FZBASE)、dt295 body $(wc -c < "$WORK/dt295_body.bin") バイト、xz body $(wc -c < "$WORK/xz_body.bin") バイト、torne body $(wc -c < "$WORK/torne_body.bin") バイト (配置 0xE1000) で生成した"
