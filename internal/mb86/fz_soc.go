// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// GV-MVP/FZ 系 (MB8AC018) の SoC 初期化と、SoC の I2C コントローラの
// 直接駆動。同じチップの GV-MVP/XZ 向けに px4_drv の xz_board.c が
// 実機で確かめた作法 (読み→計算→語書き) に倣う。FZ 固有の GPIO 値は
// fz_frontend.go 側 (純正プロキシの作法) を使う。
//
// boot0 状態では純正 I2C プロキシ (0xBD) が応答しないため、
// フロントエンドへ届くにはこの直接駆動が要る。

// FZSoCInit はクロックゲート全開、I2C コントローラの準備を行う。
func FZSoCInit(w *Window) error {
	// 0xF10114: 上位半語を 0x8008 へ (下位半語は保つ)
	if err := rmwHi(w, 0xF10114, 0x8008, 0x0000); err != nil {
		return err
	}
	// 0xF10118: クロックゲート全開 (取り込みブロック 0xD00000 もここ)
	if err := w.Write16Hi(0xF10118, 0xFFFF); err != nil {
		return err
	}
	// 0xF10128: 上位半語へ 0x6100 (マスク 0x0E0E で保つ部分あり)
	if err := rmwHi(w, 0xF10128, 0x6100, 0x0E0E); err != nil {
		return err
	}
	// I2C コントローラと端子。0xFD8010 はビット 4 だけを立てる
	// (他のビットを 0 で書くと機器が応答しなくなる。実機で確認:
	// XZ の再生表でも値の OR、マスク付き書き込みが相当する)
	if err := w.WriteMasked32(0xFD8010, 0x10, 0x10); err != nil {
		return err
	}
	old, err := w.ReadU32BE(0xFD8014)
	if err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD8014, old&0xFFFFFFEF); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD80C0, 0); err != nil {
		return err
	}
	if err := w.WriteU32BE(0xFD8FE8, 0x3C); err != nil {
		return err
	}
	return nil
}

// rmwHi は語の上位半語だけを ((半語 & keep) | value) に書き換える。
func rmwHi(w *Window, addr, value, keep uint32) error {
	old, err := w.ReadU32BE(addr)
	if err != nil {
		return err
	}
	half := ((old >> 16) & keep) | value
	return w.WriteU32BE(addr, half<<16|(old&0xFFFF))
}

// SoC の I2C コントローラ (0xFD8FE0 台、値は語の最下位バイト)。
const (
	fzI2CStatusReg = 0xFD8FE0
	fzI2CControl = 0xFD8FE4
	fzI2CData    = 0xFD8FF0

	fzI2CTimeout = 200 * time.Millisecond
)

func fzI2CReg8(w *Window, addr uint32) (uint32, error) {
	v, err := w.ReadU32BE(addr)
	if err != nil {
		return 0, err
	}
	return v & 0xFF, nil
}

func fzI2CWaitDone(w *Window, deadline time.Time) error {
	for {
		control, err := fzI2CReg8(w, fzI2CControl)
		if err != nil {
			return err
		}
		if control&1 != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("FZ I2C の完了待ちがタイムアウトした")
		}
	}
}

func fzI2CWaitIdle(w *Window, deadline time.Time) error {
	for {
		status, err := fzI2CReg8(w, fzI2CStatusReg)
		if err != nil {
			return err
		}
		if status&0x80 == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("FZ I2C のバス空き待ちがタイムアウトした")
		}
	}
}

// fzI2CSendByte は 1 バイト送って ACK を確かめる (ACK なしはエラー)。
func fzI2CSendByte(w *Window, b, control uint32, deadline time.Time) error {
	if err := w.WriteU32BE(fzI2CData, b); err != nil {
		return err
	}
	if err := w.WriteU32BE(fzI2CControl, control); err != nil {
		return err
	}
	if err := fzI2CWaitDone(w, deadline); err != nil {
		return err
	}
	status, err := fzI2CReg8(w, fzI2CStatusReg)
	if err != nil {
		return err
	}
	if status&0x10 != 0 {
		return errNACK
	}
	return nil
}

var errNACK = fmt.Errorf("I2C の ACK がない")

func fzI2CStop(w *Window) {
	_ = w.WriteU32BE(fzI2CControl, 0x42)
	_ = fzI2CWaitIdle(w, time.Now().Add(fzI2CTimeout))
}

// FZI2CBusTransfer は SoC の I2C コントローラを直接駆動する転送
// (xz_i2c_transfer と同じ作法)。
func FZI2CBusTransfer(w *Window, addr byte, wdata []byte, rlen int) ([]byte, error) {
	deadline := time.Now().Add(fzI2CTimeout)
	var retErr error
	defer fzI2CStop(w)
	if err := fzI2CWaitIdle(w, deadline); err != nil {
		return nil, err
	}
	if len(wdata) > 0 {
		if err := fzI2CSendByte(w, uint32(addr)<<1, 0x52, deadline); err != nil {
			return nil, err
		}
		for _, b := range wdata {
			if err := fzI2CSendByte(w, uint32(b), 0x52, deadline); err != nil {
				return nil, err
			}
		}
	}
	var out []byte
	if rlen > 0 {
		ctrl := uint32(0x52)
		if len(wdata) > 0 {
			ctrl = 0x72
		}
		if err := fzI2CSendByte(w, uint32(addr)<<1|1, ctrl, deadline); err != nil {
			return nil, err
		}
		for i := 0; i < rlen; i++ {
			c := uint32(0x52)
			if i+1 < rlen {
				c = 0x5A
			}
			if err := w.WriteU32BE(fzI2CControl, c); err != nil {
				return nil, err
			}
			if err := fzI2CWaitDone(w, deadline); err != nil {
				return nil, err
			}
			v, err := fzI2CReg8(w, fzI2CData)
			if err != nil {
				return nil, err
			}
			out = append(out, byte(v))
		}
	}
	_ = retErr
	return out, nil
}

// FZI2CScan は 7 ビットアドレス 0x08–0x77 へアドレスバイトだけを
// 送り、ACK が返ったアドレスの一覧を返す。
func FZI2CScan(w *Window) ([]byte, error) {
	var found []byte
	for addr := byte(0x08); addr <= 0x77; addr++ {
		deadline := time.Now().Add(fzI2CTimeout)
		if err := fzI2CWaitIdle(w, deadline); err != nil {
			return found, err
		}
		err := fzI2CSendByte(w, uint32(addr)<<1, 0x52, deadline)
		fzI2CStop(w)
		if err == nil {
			found = append(found, addr)
		}
	}
	return found, nil
}
