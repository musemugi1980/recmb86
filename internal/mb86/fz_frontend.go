// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// GV-MVP/FZ 系 (Sony MJ111 チューナーモジュール) のフロントエンド制御。
// I2C は SoC のコントローラを直接駆動して復調器 (アドレス 0x18)
// へ届ける。純正プロキシ (ベンダリクエスト 0xBD) は boot0 状態では
// 応答しないため使わない。初期化と選局の表と手順は px4_drv の
// fz_tuner.c / fz_tables.h が実機で確かめたものに倣う。
// 復調器への書きは [レジスタ, 値]、チューナーへの書きは
// 復調器の中継 [0xFE, 0xC0, レジスタ, 値]。

const (
	fzRegGPIOCnt = 0x90014
	fzRegGPIOOut = 0x90018

	fzDemodAddr = 0x18
)

// FZI2CWrite は復調器へ I2C バイト列を書く。
func FZI2CWrite(w *Window, data []byte) error {
	if _, err := FZI2CBusTransfer(w, fzDemodAddr, data, 0); err != nil {
		return fmt.Errorf("FZ I2C 書き % x: %w", data, err)
	}
	time.Sleep(2 * time.Millisecond)
	return nil
}

// FZI2CRead は復調器レジスタ reg から length バイトを読む。
func FZI2CRead(w *Window, reg byte, length int) ([]byte, error) {
	return FZI2CBusTransfer(w, fzDemodAddr, []byte{reg}, length)
}

func fzWriteTable(w *Window, rows [][]byte) error {
	for _, row := range rows {
		if err := FZI2CWrite(w, row); err != nil {
			return err
		}
	}
	return nil
}

var fzTblSwReset = [][]byte{
	{0xFE, 0xC0, 0xFF},
}

var fzTblDemodInit = [][]byte{
	{0x03, 0x80}, {0x09, 0x10}, {0x11, 0x26}, {0x12, 0x0C},
	{0x13, 0x2B}, {0x14, 0x40}, {0x16, 0x00}, {0x1C, 0x2A},
	{0x1D, 0xA0}, {0x1E, 0xA8}, {0x1F, 0xA8}, {0x30, 0x00},
	{0x31, 0x0D}, {0x32, 0x79}, {0x34, 0x0F}, {0x38, 0x00},
	{0x39, 0x94}, {0x3A, 0x20}, {0x3B, 0x21}, {0x3C, 0x3F},
	{0x71, 0x00}, {0x75, 0x28}, {0x76, 0x0C}, {0x77, 0x01},
	{0x7D, 0x80}, {0xEF, 0x01},
}

var fzTblTunerInit = [][]byte{
	{0xFE, 0xC0, 0x00, 0x3F, 0x02, 0x00, 0x03, 0x48, 0x04, 0x00,
		0x05, 0x04, 0x06, 0x10, 0x2E, 0x15, 0x30, 0x10, 0x45, 0x58,
		0x48, 0x19, 0x52, 0x03, 0x53, 0x44, 0x6A, 0x4B, 0x76, 0x00,
		0x78, 0x18, 0x7A, 0x17, 0x85, 0x06},
	{0xFE, 0xC0, 0x01, 0x01},
}

var (
	fzTblDemodWakeup = [][]byte{{0x03, 0x80}, {0x1C, 0x2A}}
	fzTblTunerWakeup = [][]byte{{0xFE, 0xC0, 0x01, 0x01}}
	fzTblAGCStop     = [][]byte{{0x25, 0x00}, {0x23, 0x4D}}
	fzTblSeqStop     = [][]byte{{0xFE, 0xC0, 0x0F, 0x00}}
	fzTblBandwidth   = [][]byte{{0xFE, 0xC0, 0x0C, 0x15}}
	fzTblDefault1    = [][]byte{{0xFE, 0xC0, 0x1F, 0x87, 0x20, 0x1F, 0x21, 0x87, 0x22, 0x1F}}
	fzTblSeqStart    = [][]byte{{0xFE, 0xC0, 0x0F, 0x01}}
	fzTblSyncSeq     = [][]byte{{0x01, 0x40}}
	fzTblAGCStart    = [][]byte{{0x23, 0x4C}}
	fzTblTSEnable    = [][]byte{{0x1E, 0x80}, {0x1F, 0x08}}
)

// FZSetGPIO はチューナーモジュールの GPIO を設定する。
func FZSetGPIO(w *Window) error {
	if err := w.Write(fzRegGPIOCnt, []byte{0x02, 0xF4}); err != nil {
		return err
	}
	return w.Write(fzRegGPIOOut, []byte{0x03, 0xFF})
}

// FZTunerInit はソフトウェアリセット → 復調器初期化 → チューナー
// 初期化を行う。戻り値は復調器レジスタ 0x03 の読み値。
func FZTunerInit(w *Window) (byte, error) {
	if err := fzWriteTable(w, fzTblSwReset); err != nil {
		return 0, err
	}
	time.Sleep(50 * time.Millisecond)
	if err := fzWriteTable(w, fzTblDemodInit); err != nil {
		return 0, err
	}
	v, err := FZI2CRead(w, 0x03, 1)
	if err != nil {
		return 0, err
	}
	if err := fzWriteTable(w, fzTblTunerInit); err != nil {
		return 0, err
	}
	return v[0], nil
}

// FZPLLDivider は物理チャンネルから周波数 (kHz) と PLL 分周値を返す。
func FZPLLDivider(channel int) (freqKHz, divider uint32) {
	freq := uint32(channel)*6000 + 395143
	return freq, (freq*64 + 500) / 1000
}

// fzCheckLock はロック判定 (0 = ロック、1 = 未ロック、2 = 判定中)。
func fzCheckLock(w *Window) (int, error) {
	r80, err := FZI2CRead(w, 0x80, 1)
	if err != nil {
		return 2, err
	}
	rb0, err := FZI2CRead(w, 0xB0, 1)
	if err != nil {
		return 2, err
	}
	r96, err := FZI2CRead(w, 0x96, 1)
	if err != nil {
		return 2, err
	}
	if r80[0]&0x28 != 0 {
		if r80[0]&0x80 != 0 {
			return 0, nil
		}
		return 1, nil
	}
	if rb0[0]&0x0F > 7 {
		if r96[0]&0xE0 != 0 {
			return 0, nil
		}
		return 1, nil
	}
	return 2, nil
}

// FZSignalRaw は信号強度の生値 (レジスタ 0x8B–0x8D) を読む。
func FZSignalRaw(w *Window) (uint32, error) {
	var raw uint32
	for _, reg := range []byte{0x8B, 0x8C, 0x8D} {
		b, err := FZI2CRead(w, reg, 1)
		if err != nil {
			return 0, err
		}
		raw = raw<<8 | uint32(b[0])
	}
	return raw, nil
}

// FZTune はチャンネルへ選局し、ロックを最大 2 秒待つ。
// 戻り値はロック成否と信号強度の生値。選局の最後に TS 出力を開く。
func FZTune(w *Window, channel int) (locked bool, raw uint32, err error) {
	freq, divider := FZPLLDivider(channel)
	if err := fzWriteTable(w, fzTblDemodWakeup); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblTunerWakeup); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblAGCStop); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblSeqStop); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblBandwidth); err != nil {
		return false, 0, err
	}
	pll := []byte{0xFE, 0xC0, 0x0D, byte(divider), 0x0E, byte(divider >> 8)}
	if err := FZI2CWrite(w, pll); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblDefault1); err != nil {
		return false, 0, err
	}
	thr := byte(0x01)
	if freq >= 333000 {
		thr = 0x41
	}
	if err := FZI2CWrite(w, []byte{0xFE, 0xC0, 0x80, thr}); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblSeqStart); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblSyncSeq); err != nil {
		return false, 0, err
	}
	if err := fzWriteTable(w, fzTblAGCStart); err != nil {
		return false, 0, err
	}
	for i := 0; i < 20; i++ {
		time.Sleep(100 * time.Millisecond)
		st, err := fzCheckLock(w)
		if err != nil {
			return false, 0, err
		}
		if st == 0 {
			locked = true
			break
		}
	}
	raw, err = FZSignalRaw(w)
	if err != nil {
		return locked, 0, err
	}
	if err := fzWriteTable(w, fzTblTSEnable); err != nil {
		return locked, raw, err
	}
	return locked, raw, nil
}
