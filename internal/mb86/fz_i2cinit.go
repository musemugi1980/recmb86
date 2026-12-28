// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

// FZ (MB8AC018) の I2C コントローラ有効化。mAgicVISION 常駐
// ファームウェアの SoC 初期化表 (記録の列) が示す作法:
// 0xFD8010 / 0xFD8014 は読み→計算→語書き (RMW) で、
// boot0 のマスク付き書き込みは使わない (FZ では機器が応答
// しなくなることを実機で確認済み)。

// FZI2CEnable は I2C コントローラを有効化する。
func FZI2CEnable(w *Window) error {
	if err := w.WriteU32BE(0xFD80C0, 0); err != nil {
		return err
	}
	old, err := w.ReadU32BE(0xFD8010)
	if err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD8010, old|0x10); err != nil {
		return err
	}
	old, err = w.ReadU32BE(0xFD8014)
	if err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD8014, old&^0x10); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD80C4, 0); err != nil {
		return err
	}
	// 制御の初期値 (常駐表では 0x40)
	return w.WriteU32BE(0xFD8FE4, 0x40)
}
