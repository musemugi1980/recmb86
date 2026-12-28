// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"

	"github.com/musemugi1980/reccommon/bcas"
)

// 内蔵カードリーダーで T=1 (ISO 7816-3) の APDU 往復を行う。
// レジスターの読み書き (カード UART) はここに残し、T=1 の
// ブロック組み立てと ATR の解析は reccommon の bcas を使う。
const (
	cardSend    = 0xFEA00C
	cardControl = 0xFEA010
	cardTX      = 0xFEA028
	cardSentLRC = 0xFEA038
)

// CardSetBaudrate は ATR の TA1 が示す速度へ UART を切り替える。
// 値の組 (baud / control / cwt / bwt) は速度ごとの実証済みの組で、
// 書き順は baud → control → cwt → bwt。
func CardSetBaudrate(w *Window, rate int) error {
	type speed struct{ baud, control, cwt, bwt uint32 }
	table := map[int]speed{
		9600:  {0xBA7F, 0, 9600, 0},
		19200: {0x5D5D, 1 << 16, 107, 36559},
		38400: {0x2EAE, 1 << 16, 107, 0xFFFF},
	}
	s, ok := table[rate]
	if !ok {
		return fmt.Errorf("未対応のカード速度 %d", rate)
	}
	for _, step := range []cardStep{
		{cardBaud, s.baud, 0},
		{cardControl, s.control, 0},
		{cardCWT, s.cwt, 0},
		{cardBWT, s.bwt, 0},
	} {
		if err := w.WriteU32BE(step.addr, step.value); err != nil {
			return fmt.Errorf("カードレジスター 0x%x への書き: %w", step.addr, err)
		}
	}
	return nil
}

// cardUART は窓経由のカード UART のフレーム読み書き。
// edcLen は EDC の長さ (LRC なら 1、CRC なら 2) で、フレームの
// 完成判定に使う。
type cardUART struct {
	w      *Window
	edcLen int
}

// WriteFrame は 1 フレームを送る: LRC レジスターを 0 に戻し、
// TX へ 1 バイトずつ書いてから送信を開始する。
func (u *cardUART) WriteFrame(frame []byte) error {
	if len(frame) == 0 || len(frame) > 255 {
		return fmt.Errorf("フレーム長が範囲外 (%d)", len(frame))
	}
	if err := u.w.WriteU32BE(cardRecvLRC, 0); err != nil {
		return err
	}
	if err := u.w.WriteU32BE(cardSentLRC, 0); err != nil {
		return err
	}
	for _, b := range frame {
		if err := u.w.WriteU32BE(cardTX, uint32(b)); err != nil {
			return err
		}
	}
	if err := u.w.WriteU32BE(cardIRQ, 0x3FF); err != nil {
		return err
	}
	if err := u.w.WriteU32BE(cardControl, 0x200); err != nil {
		return err
	}
	return u.w.WriteU32BE(cardSend, 1)
}

// ReadFrame は 1 フレーム分 (NAD/PCB/LEN + INF + EDC) が揃うまで
// FIFO を読み集める。timeout までに揃わなければエラー。
func (u *cardUART) ReadFrame(timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	var frame []byte
	for time.Now().Before(deadline) {
		fifo, err := u.w.ReadU32BE(cardFIFO)
		if err != nil {
			return nil, err
		}
		count := int(fifo >> 16)
		for i := 0; i < count; i++ {
			v, err := u.w.ReadU32BE(cardRX)
			if err != nil {
				return nil, err
			}
			frame = append(frame, byte(v))
		}
		if len(frame) >= 3 && len(frame) >= 3+int(frame[2])+u.edcLen {
			return frame[:3+int(frame[2])+u.edcLen], nil
		}
		if count == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
	return nil, fmt.Errorf("フレーム受信がタイムアウトした (%d バイトまで受信)", len(frame))
}

// CardAPDU は電源投入済みのカードと APDU を 1 往復する一連の流れ:
// ATR の解析 → 速度切り替え → T=1 初期化 → Transmit。
// 呼び出し側が CardReset と CardReadATR を済ませておくこと。
func CardAPDU(w *Window, atr, apdu []byte) ([]byte, error) {
	params, err := bcas.ParseATR(atr)
	if err != nil {
		return nil, err
	}
	if err := CardSetBaudrate(w, params.Baudrate); err != nil {
		return nil, err
	}
	edcLen := 1
	if params.UseCRC {
		edcLen = 2
	}
	s := bcas.NewT1Session(&cardUART{w: w, edcLen: edcLen}, params)
	if err := s.InitT1(); err != nil {
		return nil, err
	}
	return s.Transmit(apdu)
}
