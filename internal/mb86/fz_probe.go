// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// FZ の boot0 状態で I2C コントローラを直接駆動するための段階確認。
// 0xFD8010 への書き込み (DT295 / XZ では I2C の有効化) は FZ では
// 機器が応答しなくなることを実機で確認したため、そこを避けて
// クロック側だけを設定し、コントローラが応答するかを見る。

// FZI2CClockInit は I2C のクロック / 分周 / 補助レジスタだけを設定する
// (0xFD8010 には触らない)。
func FZI2CClockInit(w *Window) error {
	if err := w.WriteU32BE(0xFD8FF8, 6); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD8FF4, 0x10); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD8FE8, 0x3C); err != nil {
		return err
	}
	return w.WriteU32BE(0xFD8FE4, 0x42)
}

// FZI2CTryAddress はアドレスバイト 1 つだけを送り、ACK の有無を返す。
// コントローラが応答しない場合はエラーを返す。
func FZI2CTryAddress(w *Window, addr byte) (bool, error) {
	deadline := time.Now().Add(fzI2CTimeout)
	if err := fzI2CWaitIdle(w, deadline); err != nil {
		return false, fmt.Errorf("バス空き待ち: %w", err)
	}
	err := fzI2CSendByte(w, uint32(addr)<<1, 0x52, deadline)
	fzI2CStop(w)
	if err == errNACK {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
