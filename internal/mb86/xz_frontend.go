// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// GV-MVP/XZ 系のフロントエンド: 復調器 TC90512 (TC90522 系、
// I2C 0x18 が地上波、0x19 が衛星) と、その中継 (0xFE) の先の
// チューナーモジュール (I2C 0x60、Sony SMT-LJ100)。
// I2C 転送は MB8AC018 のコントローラ直接駆動 (FZ と共通の
// FZI2CBusTransfer) を使う。px4_drv の xz_frontend.c と同じ手順。

const (
	xzDemodTerrestrial = 0x18
	xzDemodSatellite   = 0x19
)

// xzFESend は表の 1 件を送り、ファームウェアの再生と同じ
// 2 ミリ秒の間隔を空ける。
func xzFESend(w *Window, e xzFEWrite, data []byte) error {
	if _, err := FZI2CBusTransfer(w, e.addr, data, 0); err != nil {
		return err
	}
	time.Sleep(2 * time.Millisecond)
	return nil
}

// XZFEInit は前面の初期化の列 (58 件) を再生する。
func XZFEInit(w *Window) error {
	for i := 0; i < xzFEInitCount; i++ {
		e := xzFEWrites[i]
		if err := xzFESend(w, e, e.data); err != nil {
			return fmt.Errorf("前面の初期化 %d 件目 (アドレス 0x%02x): %w", i, e.addr, err)
		}
	}
	return nil
}

// XZTune は選局の列 (18 件) を再生する。周波数の項目では
// チューナーのレジスタ 0x14 (下位) と 0x15 (上位) へ
// 周波数 [MHz] × 64 の整数部を差し替える。
// ch は UHF 物理チャンネル (13〜62)。
func XZTune(w *Window, ch int) error {
	freqKHz := 473143 + (ch-13)*6000
	if freqKHz < 470000 || freqKHz > 770000 {
		return fmt.Errorf("周波数 %d kHz は確認済みの範囲 (UHF) の外", freqKHz)
	}
	value := uint32(freqKHz) * 64 / 1000
	for i := 0; i < len(xzFEWrites)-xzFEInitCount; i++ {
		e := xzFEWrites[xzFEInitCount+i]
		data := append([]byte(nil), e.data...)
		if i == xzFEFreqIndex {
			if len(data) != 10 || data[0] != 0xFE || data[6] != 0x14 || data[8] != 0x15 {
				return fmt.Errorf("周波数の項目の形が想定と違う")
			}
			data[7] = byte(value)
			data[9] = byte(value >> 8)
		}
		if err := xzFESend(w, e, data); err != nil {
			return fmt.Errorf("選局 %d 件目 (アドレス 0x%02x): %w", i, e.addr, err)
		}
	}
	return nil
}

// XZFELocked は復調器のロック状態を読む
// ((0x80 & 0x28) == 0 かつ (0xB0 & 0x0F) >= 8)。
func XZFELocked(w *Window) (bool, error) {
	status, err := FZI2CBusTransfer(w, xzDemodTerrestrial, []byte{0x80}, 1)
	if err != nil {
		return false, err
	}
	quality, err := FZI2CBusTransfer(w, xzDemodTerrestrial, []byte{0xB0}, 1)
	if err != nil {
		return false, err
	}
	return status[0]&0x28 == 0 && quality[0]&0x0F >= 8, nil
}

// XZFECNRaw は復調器 0x8B から 3 バイトの C/N の生の値を読む。
func XZFECNRaw(w *Window) (uint32, error) {
	data, err := FZI2CBusTransfer(w, xzDemodTerrestrial, []byte{0x8B}, 3)
	if err != nil {
		return 0, err
	}
	return uint32(data[0])<<16 | uint32(data[1])<<8 | uint32(data[2]), nil
}

// XZFESleep は復調器を休止させる (地上波 0x03 = 0x90、
// 衛星 0x17 = 0x01)。
func XZFESleep(w *Window) error {
	if _, err := FZI2CBusTransfer(w, xzDemodTerrestrial, []byte{0x03, 0x90}, 0); err != nil {
		return err
	}
	_, err := FZI2CBusTransfer(w, xzDemodSatellite, []byte{0x17, 0x01}, 0)
	return err
}
