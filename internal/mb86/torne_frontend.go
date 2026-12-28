// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// torne (CECH-ZD1) のブリッジ初期化とフロントエンド。
// 手順は px4_drv の driver/common/torne (torne_bridge.c の
// clocks / i2c_init / torne_bridge_reset_demodulator) に倣う。
// ただし codec コア (core0 / core1) とアドレス拡張 (widen) は
// 使わない: I2C は SoC のコントローラを直接駆動し (レジスター
// 配置は FZ と同一)、TS の送出は機材内プログラムが担う。
//
// torne の 16 ビットレジスターは語の上位 16 ビットにある
// (px4 の write16 は読み→上位差し替え→書き)。

func torneWrite16(w *Window, addr uint32, value uint16) error {
	old, err := w.ReadU32BE(addr)
	if err != nil {
		return err
	}
	return w.WriteU32BE(addr, uint32(value)<<16|(old&0xFFFF))
}

func torneSet32(w *Window, addr, bits uint32) error {
	old, err := w.ReadU32BE(addr)
	if err != nil {
		return err
	}
	return w.WriteU32BE(addr, old|bits)
}

func torneClear32(w *Window, addr, bits uint32) error {
	old, err := w.ReadU32BE(addr)
	if err != nil {
		return err
	}
	return w.WriteU32BE(addr, old&^bits)
}

// torne のクロック / メモリ設定レジスター (torne_fw_gen.h)。
const (
	torneClockPLL         = 0xF1010C
	torneClockUnk114      = 0xF10114
	torneClockGates       = 0xF10118
	torneClockUnk11C      = 0xF1011C
	torneClockUnk128      = 0xF10128
	torneClockUnk12C      = 0xF1012C
	torneMemoryFormat2_1  = 0xF12144
	torneMemoryP2_2_C0    = 0xF12178
	torneMemoryP2_2_C1    = 0xF1217C
	torneMemoryP2_4_C0    = 0xF12198
	torneMemoryP2_4_C1    = 0xF1219C
	torneUSBEnable        = 0xFD8010
	torneUSBReset         = 0xFD8014
	torneUSBUnk0C0        = 0xFD80C0
	torneUSBUnk0C4        = 0xFD80C4
	torneI2CUnk18         = 0xFD8FF8
	torneI2CDivider       = 0xFD8FF4
	torneI2CClock         = 0xFD8FE8
	torneI2CControl       = 0xFD8FE4
	torneUSBBlockI2C      = 0x10 // TORNE_USB_BLOCK_I2C の値
	torneGPIODirection    = 0x90014
	torneGPIOValue        = 0x90018
)

// TorneClocks は torne_bridge の clocks() のうち、窓 (24 ビット)
// で届く範囲を実行する。各クラスタのスタンバイ解除
// (0x14D0404 等の 25 ビットアドレス) はアドレス拡張が前提の
// ため、ここでは行わない (必要かどうかは実機で切り分ける)。
func TorneClocks(w *Window) error {
	steps := []func() error{
		func() error { return torneWrite16(w, torneClockPLL, 0x8201) },
		func() error { return torneWrite16(w, torneClockUnk114, 0x8008) },
		func() error { return torneWrite16(w, torneClockGates, 0xFFFF) },
		func() error { return torneWrite16(w, torneClockUnk11C, 6) },
		func() error { return torneWrite16(w, torneClockUnk128, 0x6000) },
		func() error { return torneWrite16(w, torneClockUnk12C, 0x4007) },
		func() error { return torneWrite16(w, torneMemoryFormat2_1, 3) },
		func() error { return torneWrite16(w, torneMemoryP2_2_C0, 0x0880) },
		func() error { return torneWrite16(w, torneMemoryP2_2_C1, 0x0880) },
		func() error { return torneWrite16(w, torneMemoryP2_4_C0, 0x0880) },
		func() error { return torneWrite16(w, torneMemoryP2_4_C1, 0x0880) },
	}
	for i, s := range steps {
		if err := s(); err != nil {
			return fmt.Errorf("クロック設定 %d: %w", i, err)
		}
	}
	return nil
}

// TorneI2CInit は torne_bridge の i2c_init() (codec コアを使わ
// ない形)。I2C ブロックの有効化とコントローラ設定を行い、
// 以後は FZI2CBusTransfer で直接転送できる。
func TorneI2CInit(w *Window) error {
	if err := torneSet32(w, torneUSBEnable, torneUSBBlockI2C); err != nil {
		return err
	}
	if err := torneClear32(w, torneUSBReset, torneUSBBlockI2C); err != nil {
		return err
	}
	if err := w.WriteU32BE(torneUSBUnk0C0, 1); err != nil {
		return err
	}
	if err := w.WriteU32BE(torneUSBUnk0C0, 0); err != nil {
		return err
	}
	if err := w.WriteU32BE(torneUSBUnk0C4, 0); err != nil {
		return err
	}
	if err := torneWrite16(w, 0x90114, 0x8008); err != nil {
		return err
	}
	if err := w.WriteU32BE(torneI2CUnk18, 0x06); err != nil {
		return err
	}
	if err := w.WriteU32BE(torneI2CDivider, 0x08); err != nil {
		return err
	}
	if err := w.WriteU32BE(torneI2CClock, 0x3C); err != nil {
		return err
	}
	return w.WriteU32BE(torneI2CControl, 0x40)
}

// TorneResetDemod は復調器のリセット (GPIO のビット 0 と 6 を
// パルスする。torne_bridge_reset_demodulator と同じ)。
func TorneResetDemod(w *Window) error {
	read16 := func(addr uint32) (uint16, error) {
		v, err := w.ReadU32BE(addr)
		return uint16(v >> 16), err
	}
	value, err := read16(torneGPIOValue)
	if err != nil {
		return err
	}
	direction, err := read16(torneGPIODirection)
	if err != nil {
		return err
	}
	if err := torneWrite16(w, torneGPIOValue, (value &^ 1)|(1<<6)); err != nil {
		return err
	}
	if err := torneWrite16(w, torneGPIODirection, direction|1|(1<<6)); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	if err := torneWrite16(w, torneGPIOValue, value|1|(1<<6)); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)
	return nil
}
