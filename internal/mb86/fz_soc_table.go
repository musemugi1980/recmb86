// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import "time"

// mAgicVISION 常駐ファームウェア (FZ 版) の SoC 初期化表を
// 読み解いた記録の列。表のバイト列から復元したもので、
// 種類 (type) の意味は同じチップ (MB8AC018) の GV-MVP/XZ 向け
// px4_drv の再生コードが文書化した作法に従う:
//
//	type 0, 6: 語全体を (value | (mask & 現在の値)) にする
//	type 3:    語全体を value にする
//	type 1, 2: 上位半語だけを ((半語 & mask) | value) にする
//	type 5:    先に上位半語へ 0x1000 を足してから type 1 と同じ
//
// 半語演算の value / mask は、表の値の上位半語が使われていれば
// そちらを、なければ下位半語を使う (表の格納形式の差)。
// 0xFD8010 / 0xFD8014 はこの読み→計算→語書きで触ること
// (boot0 のマスク付き書き込みでは機器が応答しなくなる)。

// socRecord は SoC 初期化表の 1 記録 (MB8AC018 系で共通の形式)。
type socRecord struct {
	addr  uint32
	value uint32
	mask  uint32
	delay time.Duration
	typ   int
}

var fzSocRecords = []socRecord{
	{0xF10114, 0x00008008, 0x00000000, 0, 1},
	{0xF10118, 0x0000FFFF, 0x00000000, 0, 1},
	{0xF1011C, 0x00000006, 0x00000000, 0, 1},
	{0xF10120, 0x00000100, 0x00001080, 0, 1},
	{0xF10124, 0x0000128A, 0x00000000, 0, 1},
	{0xF10128, 0x00006100, 0x00000E0E, 0, 1},
	{0xF1012C, 0x00004007, 0x000021F8, 0, 1},
	{0xF10014, 0x0000D0F4, 0x0000FFFF, 0, 1},
	{0xF10018, 0x00000004, 0x0000FF1B, 10 * time.Millisecond, 5},
	{0xF10018, 0x00000044, 0x0000FF1B, 10 * time.Millisecond, 5},
	{0xF10018, 0x000000C4, 0x0000FF1B, 1000 * time.Millisecond, 5},
	{0xF10018, 0x000000E4, 0x0000FF1B, 10 * time.Millisecond, 5},
	{0xF1010C, 0x00000000, 0x7FFF0000, 0, 1},
	{0xF1010C, 0x00000000, 0x00FF0000, 0, 1},
	{0xF1010C, 0x02000000, 0x00FF0000, 0, 1},
	{0xF10128, 0x00002100, 0x0000CEFF, 0, 2},
	{0xF1010C, 0x00008200, 0x000000FF, 0, 1},
	{0xFD8010, 0x00000010, 0xFFFFFFFF, 0, 0},
	{0xFD8014, 0x00000000, 0xFFFFFFEF, 0, 0},
	{0xFD80C0, 0x00000001, 0x00000000, 0, 3},
	{0xFD80C0, 0x00000000, 0x00000000, 0, 3},
	{0xFD80C4, 0x00000000, 0x00000000, 0, 6},
	{0xFD8FF8, 0x00000006, 0x00000000, 0, 6},
	{0xFD8FF4, 0x00000010, 0x00000000, 0, 6},
	{0xFD8FE8, 0x0000003C, 0x00000000, 0, 6},
	{0xFD8FE4, 0x00000040, 0x00000000, 0, 3},
}

// FZSoCReplay は FZ の初期化表を順に再生する。
func FZSoCReplay(w *Window) error {
	return replaySoCRecords(w, fzSocRecords)
}

// replaySoCRecords は SoC 初期化表を順に再生する (MB8AC018 系共通)。
func replaySoCRecords(w *Window, records []socRecord) error {
	for _, r := range records {
		old, err := w.ReadU32BE(r.addr)
		if err != nil {
			return err
		}
		var value uint32
		switch r.typ {
		case 3:
			value = r.value
		case 0, 6:
			value = r.value | (r.mask & old)
		default: // 1, 2, 5: 上位半語だけ
			v16 := uint32(uint16(r.value))
			m16 := uint32(uint16(r.mask))
			if r.value>>16 != 0 || r.mask>>16 != 0 {
				v16 = r.value >> 16
				m16 = r.mask >> 16
			}
			half := old >> 16
			if r.typ == 5 {
				half |= 0x1000
			}
			half = ((half & m16) | v16) & 0xFFFF
			value = half<<16 | (old & 0xFFFF)
		}
		if err := w.WriteU32BE(r.addr, value); err != nil {
			return err
		}
		if r.delay > 0 {
			time.Sleep(r.delay)
		}
	}
	return nil
}
