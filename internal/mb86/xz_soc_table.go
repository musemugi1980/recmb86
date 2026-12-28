// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import "time"

// GV-MVP/XZ 系の SoC 初期化表。mAgicVISION 常駐ファームウェアの
// 表 (27 件 + 永続の 8 語) から、px4_drv の実機試験 (ddmin) で
// 地上波の受信に必要と確かめた 9 件 (xz_board.c の soc_records)。
// 値と順序はファームウェアの動作の観察による事実。
// 0xFD8010 / 0xFD8014 は読み→計算→語書き (RMW) で触ること
// (FZ で実証済みの注意と同じ)。

var xzSocRecords = []socRecord{
	{0xF10114, 0x00008008, 0x00000000, 0, 1},
	{0xF10118, 0x0000FFFF, 0x00000000, 0, 1}, // クロックゲート全開 (取り込み 0xD00000 もここ)
	{0xF10128, 0x00006100, 0x00000E0E, 0, 1},
	{0xF10014, 0x0000D0F4, 0x0000FFFF, 0, 1},
	{0xF10018, 0x000000E4, 0x0000FF1B, 10 * time.Millisecond, 5},
	{0xFD8010, 0x00000010, 0xFFFFFFFF, 0, 0}, // I2C コントローラと端子
	{0xFD8014, 0x00000000, 0xFFFFFFEF, 0, 0},
	{0xFD80C0, 0x00000000, 0x00000000, 0, 3},
	{0xFD8FE8, 0x0000003C, 0x00000000, 0, 6},
}

// XZSoCReplay は XZ の初期化表 (9 件) を再生する。
func XZSoCReplay(w *Window) error {
	return replaySoCRecords(w, xzSocRecords)
}
