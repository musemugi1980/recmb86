// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import "fmt"

// GV-MVP/FZ 系 (MB86H57A) のアドレス。根拠は手元の boot0 解析と
// gateway 設計解析 (§4 主案 A)。
const (
	// AddrChipWindow はチップ識別窓の先頭。
	AddrChipWindow = 0x80000
	// AddrState は状態語。起動直後は 0。
	AddrState = 0x82008

	// AddrHook は FZ 主案のフック窓: IN ハンドラの先行コピーループ
	// (0xE9A74–0xE9A9F、44 バイト) を差し替える。到達時点のレジスタは
	// r8 = 制御ブロック、r9 = wLength、r11 = SETUP ポインタで、
	// 制御ブロック +0x44 に変換後アドレス、+0x48 に wLength がある。
	AddrHook = 0xE9A74
	LenHook  = 44
	// AddrResume はコピーループ直後の合流点。body はここへ復帰する。
	AddrResume = 0xE9AA0

	// AddrSignature は loader が確認する boot0 署名 (8 バイト)。
	AddrSignature = 0xE9CE8
	LenSignature  = 8

	// AddrCtrlBlock は boot0 の窓制御ブロック兼データバッファ (RAM)。
	// FZ 主案では staging を兼ねる: 対象アドレスがこの番地で
	// wLength が 64 の IN 転送がディスパッチの合図。
	AddrCtrlBlock = 0xC4614
	// DispatchLength はディスパッチ合図の転送長。
	DispatchLength = 64

	// AddrBodyXZ は XZ プロファイルの body 配置 (0xEA61C)。
	// FZ ではこの範囲は boot0 の現役コードなので、書き込み対象には
	// ならない (照合のみ)。
	AddrBodyXZ = 0xEA61C
	CapBodyXZ  = 2236

	// AddrBodyCandidate は body 配置候補 (1) の先頭 (boot0 シャドウの
	// 続き、0xEB000 ページ)。書き換え可能で実行可能な RAM かは
	// 未検証で、実機の書き込み実測で決める。
	AddrBodyCandidate = 0xEB000
)

// Boot0Base は boot0 ダンプのベースアドレス。
const Boot0Base = 0xE9000

// Boot0Size はダンプの長さ (0xE9000–0xEAFFF)。
const Boot0Size = 8192

// activeBoot0 は照合に使う boot0 ダンプ。ベンダーの実ダンプは
// リポジトリへ入れないため、既定は決定的な合成パターンで、
// 実機の照合には LoadBoot0Dump で手元の実ダンプを与える。
var activeBoot0 = makeSyntheticBoot0()

func makeSyntheticBoot0() []byte {
	b := make([]byte, Boot0Size)
	for i := range b {
		b[i] = byte((i*37 + 11) & 0xFF)
	}
	return b
}

// LoadBoot0Dump は照合用の boot0 ダンプを差し替える。
func LoadBoot0Dump(data []byte) error {
	if len(data) != Boot0Size {
		return fmt.Errorf("boot0 ダンプは %d バイトのはず (got %d)", Boot0Size, len(data))
	}
	activeBoot0 = append([]byte(nil), data...)
	return nil
}

// Boot0Dump は現在の照合用ダンプを返す。
func Boot0Dump() []byte { return activeBoot0 }

// DumpBytes はダンプに含まれるアドレス範囲の期待バイトを返す。
// ダンプ外なら ok=false。
func DumpBytes(addr uint32, length int) ([]byte, bool) {
	if addr < Boot0Base {
		return nil, false
	}
	off := int(addr - Boot0Base)
	if off+length > len(activeBoot0) {
		return nil, false
	}
	return activeBoot0[off : off+length], true
}
