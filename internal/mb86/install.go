// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"encoding/binary"
)

// パケット (64 バイト、big-endian) は全ターゲット共通のレイアウト:
// +0 magic (機種ごと)、+4 連番、+8 操作番号 (応答では状態)、
// +12/+16 引数と結果、+20 ABI 版、+24.. 結果データ。
const (
	// PacketMagicFZ は FZ 用の magic 'FZ86'。
	PacketMagicFZ = 0x465A3836
	// PacketSize はパケット長。
	PacketSize = 64

	// OpPing は生存確認の操作番号。
	OpPing = 1
	// OpPeek は CPU アドレスの 1 語を読む操作番号 (窓アドレスでは
	// ない。窓アドレスは CPUAddrForWindow で変換してから渡す)。
	OpPeek = 2
	// OpMemTest はリング先頭の SDRAM 書き読み確認 (DT295 のみ)。
	OpMemTest = 3
	// OpPump はリングから bulk IN の FIFO へ送る操作 (DT295 のみ)。
	OpPump = 4

	// StatusOK は応答の状態 (成功)。
	StatusOK = 0
	// StatusInvalid は応答の状態 (未知の操作)。
	StatusInvalid = 5
)

// BuildPacket はターゲットの magic で要求パケットを組み立てる。
func BuildPacket(t Target, seq, op, arg0, arg1 uint32) []byte {
	pkt := make([]byte, PacketSize)
	binary.BigEndian.PutUint32(pkt[0:], t.PacketMagic())
	binary.BigEndian.PutUint32(pkt[4:], seq)
	binary.BigEndian.PutUint32(pkt[8:], op)
	binary.BigEndian.PutUint32(pkt[12:], arg0)
	binary.BigEndian.PutUint32(pkt[16:], arg1)
	return pkt
}

// PacketWord はパケットの 32 ビット語を読む。
func PacketWord(pkt []byte, off int) uint32 {
	return binary.BigEndian.Uint32(pkt[off:])
}
