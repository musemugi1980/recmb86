// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// PIX-DT295 / DT195 のフロントエンド (地上波) の制御。
// チップ側の設定、I2C コントローラ、復調器 (TC90522 系、I2C 0x10) と
// チューナー (MxL603 系、復調器の中継の先) の手順は、px4_drv の
// dt295_board.c / dt295_frontend.c が実機で確かめた値と並びに倣う。
// DT195 は復調器が TC90532XBG だが、同じ初期化と選局でロックする
// ことが実機で確認されている (2026-12-12)。

// チップ側の設定レジスター。
const (
	chipClockGates = 0xF10118
	chipPinA       = 0xF10014
	chipPinB       = 0xF10018
	chipUnk114     = 0xF10114
)

// BoardOpen はチップ側の設定と I2C コントローラの準備を行う
// (dt295_board_open の後半。起動直後状態の確認は呼び出し側の前提)。
func BoardOpen(w *Window) error {
	if err := w.Write16Hi(chipClockGates, 0xFFFF); err != nil {
		return err
	}
	if err := w.Write16Hi(chipPinA, 0xD082); err != nil {
		return err
	}
	if err := w.Write16Hi(chipPinB, 0x0002); err != nil {
		return err
	}
	if err := w.Write(chipUnk114, []byte{0x80, 0x20, 0x00, 0x00}); err != nil {
		return err
	}
	// I2C コントローラの準備 (マスク付き書き込みの列)
	for _, s := range []struct {
		addr, value, mask uint32
	}{
		{i2cEnable, 0x10, 0x10},
		{i2cReset, 0, 0x10},
		{i2cUnk0B0, 1, 1},
		{i2cUnk0C0, 0, 0xFFFFFFFF},
		{i2cUnk18, 6, 0xFFFFFFFF},
		{i2cDivider, 0x10, 0xFFFFFFFF},
		{i2cClock, 0x3C, 0xFFFFFFFF},
		{i2cControl, 0x42, 0xFFFFFFFF},
	} {
		if err := w.WriteMasked32(s.addr, s.value, s.mask); err != nil {
			return fmt.Errorf("I2C 準備 0x%x: %w", s.addr, err)
		}
	}
	return nil
}

// I2C コントローラのレジスター (語の最下位バイトが値)。
const (
	i2cEnable  = 0xFD8010
	i2cReset   = 0xFD8014
	i2cUnk0B0  = 0xFD80B0
	i2cUnk0C0  = 0xFD80C0
	i2cStatus  = 0xFD8FE0 // bit7 バス使用中、bit4 ACK なし
	i2cControl = 0xFD8FE4 // bit5 再スタート、bit4 開始、bit3 受信 ACK、bit0 1 バイト終了
	i2cClock   = 0xFD8FE8
	i2cData    = 0xFD8FF0
	i2cDivider = 0xFD8FF4
	i2cUnk18   = 0xFD8FF8

	i2cTimeout = 200 * time.Millisecond
)

func i2cReg8(w *Window, addr uint32) (uint32, error) {
	v, err := w.ReadU32BE(addr)
	if err != nil {
		return 0, err
	}
	return v & 0xFF, nil
}

func i2cWaitDone(w *Window, deadline time.Time) error {
	for {
		control, err := i2cReg8(w, i2cControl)
		if err != nil {
			return err
		}
		if control&1 != 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("I2C の完了待ちがタイムアウトした")
		}
	}
}

func i2cWaitIdle(w *Window, deadline time.Time) error {
	for {
		status, err := i2cReg8(w, i2cStatus)
		if err != nil {
			return err
		}
		if status&0x80 == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("I2C のバス空き待ちがタイムアウトした")
		}
	}
}

func i2cCheckACK(w *Window, nackErr error) error {
	status, err := i2cReg8(w, i2cStatus)
	if err != nil {
		return err
	}
	if status&0x10 != 0 {
		return nackErr
	}
	return nil
}

// I2CTransfer は I2C の書き (wdata) と読み (rlen バイト) を 1 回の
// 転送で行う (dt295_i2c_transfer と同じ作法)。
func I2CTransfer(w *Window, addr byte, wdata []byte, rlen int) ([]byte, error) {
	if len(wdata)+rlen == 0 || len(wdata)+rlen > 40 {
		return nil, fmt.Errorf("I2C 転送の長さが範囲外 (%d + %d)", len(wdata), rlen)
	}
	deadline := time.Now().Add(i2cTimeout)
	defer func() {
		// 停止: 開始ビットを落としてバスが空くのを待つ
		if err := w.WriteMasked32(i2cControl, 0x42, 0xFFFFFFFF); err == nil {
			_ = i2cWaitIdle(w, time.Now().Add(i2cTimeout))
		}
	}()
	if err := i2cWaitIdle(w, deadline); err != nil {
		return nil, err
	}
	wr := func(a, v uint32) error { return w.WriteMasked32(a, v, 0xFFFFFFFF) }
	if len(wdata) > 0 {
		if err := wr(i2cData, uint32(addr)<<1); err != nil {
			return nil, err
		}
		if err := wr(i2cControl, 0x52); err != nil {
			return nil, err
		}
		if err := i2cWaitDone(w, deadline); err != nil {
			return nil, err
		}
		if err := i2cCheckACK(w, fmt.Errorf("I2C 0x%02x: アドレスへの ACK がない", addr)); err != nil {
			return nil, err
		}
		for _, b := range wdata {
			if err := wr(i2cData, uint32(b)); err != nil {
				return nil, err
			}
			if err := wr(i2cControl, 0x52); err != nil {
				return nil, err
			}
			if err := i2cWaitDone(w, deadline); err != nil {
				return nil, err
			}
			if err := i2cCheckACK(w, fmt.Errorf("I2C 0x%02x: データへの ACK がない", addr)); err != nil {
				return nil, err
			}
		}
	}
	var out []byte
	if rlen > 0 {
		if err := wr(i2cData, uint32(addr)<<1|1); err != nil {
			return nil, err
		}
		ctrl := uint32(0x52)
		if len(wdata) > 0 {
			ctrl = 0x72 // 書きの後の再スタート
		}
		if err := wr(i2cControl, ctrl); err != nil {
			return nil, err
		}
		if err := i2cWaitDone(w, deadline); err != nil {
			return nil, err
		}
		if err := i2cCheckACK(w, fmt.Errorf("I2C 0x%02x: 読みアドレスへの ACK がない", addr)); err != nil {
			return nil, err
		}
		for i := 0; i < rlen; i++ {
			c := uint32(0x52)
			if i+1 < rlen {
				c = 0x5A // 最後以外は ACK を返す
			}
			if err := wr(i2cControl, c); err != nil {
				return nil, err
			}
			if err := i2cWaitDone(w, deadline); err != nil {
				return nil, err
			}
			v, err := i2cReg8(w, i2cData)
			if err != nil {
				return nil, err
			}
			out = append(out, byte(v))
		}
	}
	return out, nil
}

// I2CScan は BoardOpen 済みのバスで 7 ビットアドレス 0x08–0x77 へ
// アドレスバイトだけを送り、ACK が返ったアドレスの一覧を返す
// (調査用。DT295 系の I2C コントローラ作法を使う)。
func I2CScan(w *Window) ([]byte, error) {
	var found []byte
	for addr := byte(0x08); addr <= 0x77; addr++ {
		deadline := time.Now().Add(i2cTimeout)
		if err := i2cWaitIdle(w, deadline); err != nil {
			return found, err
		}
		ack := false
		if err := w.WriteMasked32(i2cData, uint32(addr)<<1, 0xFFFFFFFF); err == nil {
			if err := w.WriteMasked32(i2cControl, 0x52, 0xFFFFFFFF); err == nil {
				if err := i2cWaitDone(w, deadline); err == nil {
					if st, err := i2cReg8(w, i2cStatus); err == nil && st&0x10 == 0 {
						ack = true
					}
				}
			}
		}
		// 停止条件を出してバスを空ける
		_ = w.WriteMasked32(i2cControl, 0x42, 0xFFFFFFFF)
		_ = i2cWaitIdle(w, time.Now().Add(i2cTimeout))
		if ack {
			found = append(found, addr)
		}
	}
	return found, nil
}

// 復調器とチューナーのレジスター。
const (
	demodAddr = 0x10

	demodTSOutputSelect = 0x0E
	demodTSPins         = 0x1D
	demodReg1C          = 0x1C
	demodLockAssist     = 0x01
	demodStatus         = 0x80
	demodCNR            = 0x8B
	demodAGCStatus      = 0xB0

	tunerRelay      = 0xFE
	tunerAddress    = 0xC0
	tunerXTALCal    = 0x03
	tunerIFPathGain = 0x05
	tunerCNRBoost   = 0x08
	tunerPower      = 0x0B
	tunerFreqLow    = 0x10
	tunerFreqHigh   = 0x11
	tunerStartTune  = 0x12
	tunerBandA      = 0x31
	tunerBandB      = 0x7C
)

func demodWrite(w *Window, reg, value byte) error {
	_, err := I2CTransfer(w, demodAddr, []byte{reg, value}, 0)
	return err
}

func demodRead(w *Window, reg byte, length int) ([]byte, error) {
	return I2CTransfer(w, demodAddr, []byte{reg}, length)
}

func tunerWrite(w *Window, reg, value byte) error {
	_, err := I2CTransfer(w, demodAddr, []byte{tunerRelay, tunerAddress, reg, value}, 0)
	return err
}

// FEInit はフロントエンドの最小初期化 (dt295_fe_init と同じ 6 書き)。
func FEInit(w *Window) error {
	if err := demodWrite(w, demodTSOutputSelect, 0x71); err != nil {
		return err
	}
	if err := demodWrite(w, demodTSPins, 0x02); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerXTALCal, 0x01); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerIFPathGain, 0x1B); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerCNRBoost, 0x05); err != nil {
		return err
	}
	return demodWrite(w, demodReg1C, 0x20)
}

// FETune は周波数 (kHz) へ選局する (dt295_fe_tune と同じ並び)。
func FETune(w *Window, freqKHz uint32) error {
	if freqKHz < 90000 || freqKHz > 770000 {
		return fmt.Errorf("周波数 %d kHz が範囲外", freqKHz)
	}
	value := (uint64(freqKHz)*64 + 500) / 1000
	if err := demodWrite(w, demodLockAssist, 0x40); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerStartTune, 0x00); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerPower, 0x01); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerFreqLow, byte(value)); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerFreqHigh, byte(value>>8)); err != nil {
		return err
	}
	bandA, bandB := byte(0x81), byte(0x1F)
	if freqKHz >= 700000 {
		bandA, bandB = 0x91, 0x9F
	}
	if err := tunerWrite(w, tunerBandA, bandA); err != nil {
		return err
	}
	if err := tunerWrite(w, tunerBandB, bandB); err != nil {
		return err
	}
	return tunerWrite(w, tunerStartTune, 0x01)
}

// FELocked は復調器のロック判定 (状態 0x80 の bit5/bit3 が 0 で、
// AGC 状態 0xB0 の下位 4 ビットが 8 以上)。
func FELocked(w *Window) (bool, error) {
	status, err := demodRead(w, demodStatus, 1)
	if err != nil {
		return false, err
	}
	if status[0]&0x28 != 0 {
		return false, nil
	}
	agc, err := demodRead(w, demodAGCStatus, 1)
	if err != nil {
		return false, err
	}
	return agc[0]&0x0F >= 8, nil
}

// FECNRaw は C/N の生値 (3 バイト) を読む。小さいほど良い。
func FECNRaw(w *Window) (uint32, error) {
	data, err := demodRead(w, demodCNR, 3)
	if err != nil {
		return 0, err
	}
	return uint32(data[0])<<16 | uint32(data[1])<<8 | uint32(data[2]), nil
}

