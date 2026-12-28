// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"encoding/binary"
	"fmt"

	rects "github.com/musemugi1980/reccommon/ts"
)

// PIX-DT295 / DT195 の取り込みブロック (ベース 0x1900000) の設定。
// 窓の変換即値 (0xEA3D8 / 0xE9EBC) を差し替えると、窓アドレス
// 0x80000 から取り込みブロックへ届く。設定値と並びは px4_drv の
// dt295_board.c (cap_config / cap_start / cap_stop) が実機で
// 確かめたものに倣う。
const (
	windowImmA     = 0xEA3D8
	windowImmB     = 0xE9EBC
	windowDefault  = 0x00F00000
	captureBase    = 0x01900000
	captureWinBase = 0x80000

	// RingBasePhys はリングの物理アドレス、RingSize はその大きさ。
	RingBasePhys = 0x0138EC00
	RingSize     = 0x30000
	// RingUnit はリングの 1 単位 (タイムスタンプ 4 バイト + TS 188)。
	RingUnit = rects.UnitSize
)

// WindowSetBase は窓の変換即値を base へ差し替え、読み戻して確かめる。
func WindowSetBase(w *Window, base uint32) error {
	var data [4]byte
	binary.BigEndian.PutUint32(data[:], base)
	if err := w.Write(windowImmA, data[:]); err != nil {
		return err
	}
	if err := w.Write(windowImmB, data[:]); err != nil {
		return err
	}
	for _, addr := range []uint32{windowImmA, windowImmB} {
		back, err := w.Read(addr, 4)
		if err != nil {
			return err
		}
		if binary.BigEndian.Uint32(back) != base {
			return fmt.Errorf("窓即値 0x%x の読み戻しが 0x%08x でない", addr, base)
		}
	}
	return nil
}

// WindowRestoreBase は窓の変換即値を既定 (0xF00000) へ戻す。
func WindowRestoreBase(w *Window) error {
	return WindowSetBase(w, windowDefault)
}

func blkAddr(reg uint32) uint32 {
	return captureWinBase + (reg - 0x1900000)
}

func blkRead(w *Window, reg uint32) (uint32, error) {
	return w.ReadU32BE(blkAddr(reg))
}

func blkWrite(w *Window, reg, value uint32) error {
	return w.WriteMasked32(blkAddr(reg), value, 0xFFFFFFFF)
}

func blkMask(w *Window, reg, value, mask uint32) error {
	return w.WriteMasked32(blkAddr(reg), value, mask)
}

type capWrite struct {
	reg, value, mask uint32
}

// capConfig は取り込みブロックの設定列 (リセット解除 → 入力停止 →
// ポートとパケット形式 → タイムスタンプ → リング → 入力開始)。
var capConfig = []capWrite{
	{0x19000C4, 0x00000000, 0xFFFFFFFF},
	{0x1900004, 0x001F11FF, 0xFFFFFFFF},
	{0x1900000, 0x3002FFFF, 0xFFFFFFFF},
	{0x1900000, 0x00020000, 0xFFFFFFFF},
	{0x1900004, 0x00001100, 0xFFFFFFFF},
	{0x1901040, 0x00000000, 0xFFFFFFFF},
	{0x1901064, 0x00000000, 0xFFFFFFFF},
	{0x19010A0, 0x00000000, 0xFFFFFFFF},
	{0x19010A4, 0x00000000, 0xFFFFFFFF},
	{0x19010A8, 0x00000000, 0xFFFFFFFF},
	{0x1901000, 0x06000000, 0xFFFF0000},
	{0x1901020, 0x02000000, 0xFFFFFFFF},
	{0x1901004, 0x04000000, 0xFFFFFFFF},
	{0x1901000, 0x00000000, 0x0000FFFF},
	{0x1901044, 0x00BC0000, 0xFFFFFFFF},
	{0x1901048, 0x47000000, 0xFFFFFFFF},
	{0x190104C, 0x00FFFFFF, 0xFFFFFFFF},
	{0x1901050, 0x00000000, 0xFFFFFFFF},
	{0x1901060, 0x00000000, 0xFFFFFFFF},
	{0x1901080, 0x01000000, 0xFFFFFFFF},
	{0x1901088, 0x00000000, 0xFFFFFFFF},
	{0x190108C, 0xFFFFFFFF, 0xFFFFFFFF},
	{0x1901084, 0x00000000, 0xFFFFFFFF},
	{0x1901090, 0x01000000, 0xFFFFFFFF},
	{0x1902020, 0x0138EC00, 0xFFFFFFFF},
	{0x1902024, 0x00030000, 0xFFFFFFFF},
	{0x1902028, 0x00000000, 0xFFFFFFFF},
	{0x190202C, 0x00000000, 0xFFFFFFFF},
	{0x1902030, 0x00000000, 0xFFFFFFFF},
	{0x1902000, 0x03020300, 0xFFFFFFFF},
	{0x1901000, 0x06070000, 0xFFFF0000},
	{0x1901040, 0x00000000, 0xFFFFFFFF},
	{0x1901020, 0x00000000, 0xFFFFFFFF},
	{0x1901040, 0x03000000, 0xFFFFFFFF},
	{0x19010A4, 0x13170400, 0xFFFFFFFF},
	{0x1900484, 0x01000000, 0xFFFFFFFF},
	{0x1900488, 0x206C0000, 0xFFFFFFFF},
}

// CapStart は窓を取り込みブロックへ向け直し、止めてから設定列を書く。
// ライタの開始は CapRun で分けて行う (読み出し側が動き出してから)。
func CapStart(w *Window) error {
	if err := WindowSetBase(w, captureBase); err != nil {
		return err
	}
	if err := CapStop(w); err != nil {
		return err
	}
	for i, s := range capConfig {
		if err := blkMask(w, s.reg, s.value, s.mask); err != nil {
			_ = CapStop(w)
			_ = WindowRestoreBase(w)
			return fmt.Errorf("取り込み設定 %d 段目 (0x%x): %w", i, s.reg, err)
		}
	}
	return nil
}

// CapStop はライタを止め、入力を閉じる。
func CapStop(w *Window) error {
	if err := blkWrite(w, 0x1902010, 0x04000000); err != nil {
		return err
	}
	if err := blkWrite(w, 0x1901040, 0); err != nil {
		return err
	}
	return blkWrite(w, 0x1901020, 0x02000000)
}

// CapRun はライタを開始する。
func CapRun(w *Window) error {
	return blkWrite(w, 0x1902010, 0x02000000)
}

// CapWptr はリングの書き込み位置 (リング先頭からのバイト数) を読む。
func CapWptr(w *Window) (uint32, error) {
	return blkRead(w, 0x1902028)
}

// CapSetRptr はリングの読み出し位置を書く。
func CapSetRptr(w *Window, rptr uint32) error {
	return blkWrite(w, 0x190202C, rptr)
}
