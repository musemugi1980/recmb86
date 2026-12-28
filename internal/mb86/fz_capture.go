// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import "fmt"

// GV-MVP/FZ 系 (MB8AC018) の取り込みブロック (0xD00000 台)。
// 同じチップの GV-MVP/XZ 向けに px4_drv の xz_board.c が実機で
// 確かめた設定列を使う。窓から CPU アドレスへ直接届く
// (DT295 のような窓ベースの差し替えは要らない)。
// リングは 0x8138EC00 から 0x30000 バイト、1 単位は
// タイムスタンプ 4 バイト + TS 188 バイト = 192 バイト。

type fzRegWrite struct {
	addr, value uint32
}

var fzCapRelease = []fzRegWrite{
	{0xD000C4, 0}, {0xD00000, 0xFFFFFFFF}, {0xD00004, 0x001F33FF},
	{0xD00000, 0x30030FFF}, {0xD00000, 0x00030000}, {0xD00004, 0x00003305},
}

var fzCapConfig = []fzRegWrite{
	{0xD01040, 0}, {0xD01064, 0}, {0xD010A0, 0}, {0xD010A4, 0}, {0xD010A8, 0},
	{0xD01020, 0x02000000},
	{0xD01004, 0x04000000}, {0xD01044, 0x00BC0000},
	{0xD01048, 0x47000000},
	{0xD0104C, 0x00FFFFFF}, {0xD01050, 0}, {0xD01060, 0},
	{0xD01000, 0x06070000},
	{0xD01080, 0x01000000},
	{0xD01088, 0}, {0xD0108C, 0xFFFFFFFF}, {0xD01084, 0}, {0xD01090, 0x01000000},
	{0xD02028, 0}, {0xD0202C, 0}, {0xD02030, 0}, {0xD02038, 0},
	{0xD02000, 0x03020300}, {0xD02020, 0x8138EC00}, {0xD02024, 0x30000},
	{0xD00004, 0x00043305},
}

var fzCapRun = []fzRegWrite{
	{0xD02010, 0x04000000}, {0xD01040, 0}, {0xD01020, 0x02000000},
	{0xD02028, 0}, {0xD0202C, 0}, {0xD02030, 0}, {0xD02038, 0},
	{0xD01020, 0}, {0xD01040, 0x03000000}, {0xD010A4, 0x13170400},
	{0xD00484, 0x01000000}, {0xD00488, 0x206C0000}, {0xD02010, 0x02000000},
}

var fzCapStop = []fzRegWrite{
	{0xD02010, 0x04000000}, {0xD01040, 0}, {0xD01020, 0x02000000},
}

func fzWriteList(w *Window, list []fzRegWrite) error {
	for _, e := range list {
		if err := w.WriteU32BE(e.addr, e.value); err != nil {
			return err
		}
	}
	return nil
}

// FZCapStart は取り込みブロックを設定する。途中で書き込みが
// 保持されるか (ゲートが開いているか) を確かめる。
func FZCapStart(w *Window) error {
	if err := fzWriteList(w, fzCapRelease); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xD01044, 0x00BC0000); err != nil {
		return err
	}
	back, err := w.ReadU32BE(0xD01044)
	if err != nil {
		return err
	}
	if back != 0x00BC0000 {
		return fmt.Errorf("取り込みブロックの書き込みが保持されない (読み戻し 0x%08x)", back)
	}
	return fzWriteList(w, fzCapConfig)
}

// FZCapRun は入力とライタを開始する。
func FZCapRun(w *Window) error {
	return fzWriteList(w, fzCapRun)
}

// FZCapStop はライタを止め、入力を閉じる。
func FZCapStop(w *Window) error {
	return fzWriteList(w, fzCapStop)
}

// FZCapWptr はリングの書き込み位置を返す。
func FZCapWptr(w *Window) (uint32, error) {
	v, err := w.ReadU32BE(0xD02028)
	if err != nil {
		return 0, err
	}
	return v % 0x30000, nil
}

// FZCapSetRptr はリングの読み出し位置を設定する (192 バイト単位)。
func FZCapSetRptr(w *Window, rptr uint32) error {
	if rptr >= 0x30000 || rptr%192 != 0 {
		return fmt.Errorf("読み出し位置が不正: 0x%x", rptr)
	}
	return w.WriteU32BE(0xD0202C, rptr)
}
