// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"fmt"
	"time"
)

// DT295 / DT195 の内蔵カードリーダーの確認。レジスター配置と手順は
// px4_drv の driver/common/dt295/dt295_card.c と
// driver/common/torne/torne_card.c の実証済みの作法に倣う。
// カードはホストが窓経由で直接操作する (機材内プログラムは使わない)。
const (
	cardEnable   = 0xFEA000
	cardLines    = 0xFEA004
	cardBaud     = 0xFEA008
	cardFIFO     = 0xFEA014
	cardIRQMask  = 0xFEA018
	cardIRQ      = 0xFEA01C
	cardCWT      = 0xFEA020
	cardBWT      = 0xFEA024
	cardRX       = 0xFEA02C
	cardPower    = 0xFEA034
	cardRecvLRC  = 0xFEA03C
	cardNoCardBit = 10

	pinWordPolarity = 0xF00220 // 下位バイトが極性
	pinWordInsert   = 0xF00224 // 上位バイトが挿入
	pinWordOther    = 0xF0022C // bit15-8 が第 3 の端子
)

// CardDetect はカードの挿入を判定する。判定式は系統で違うため
// ターゲットの CardPresent に委ねる。
func CardDetect(w *Window, t Target) (bool, error) {
	irq, err := w.ReadU32BE(cardIRQ)
	if err != nil {
		return false, err
	}
	insert, err := w.ReadU32BE(pinWordInsert)
	if err != nil {
		return false, err
	}
	return t.CardPresent(irq, insert), nil
}

type cardStep struct {
	addr  uint32
	value uint32
	wait  time.Duration
}

func runCardSteps(w *Window, steps []cardStep) error {
	for _, s := range steps {
		if err := w.WriteU32BE(s.addr, s.value); err != nil {
			return fmt.Errorf("カードレジスター 0x%x への書き: %w", s.addr, err)
		}
		if s.wait > 0 {
			time.Sleep(s.wait)
		}
	}
	return nil
}

// cardResetter は系統専用のリセット列を持つターゲットが
// 任意で満たすインターフェース (torne 用)。
type cardResetter interface {
	ResetCard(w *Window) error
}

// cardPowerDowner は系統専用の電源停止列を持つターゲットが
// 任意で満たすインターフェース (torne 用)。
type cardPowerDowner interface {
	PowerDownCard(w *Window) error
}

// CardReset は電源投入とリセットの 17 段を実行する
// (dt295_card_reset / xz_card_reset と同じ並びと待ち)。
// 途中で LINES へ書く値 (third) は系統で違うためターゲットに委ねる。
// 専用列を持つターゲット (torne) はそちらへ委ねる。
func CardReset(w *Window, t Target) error {
	if r, ok := t.(cardResetter); ok {
		return r.ResetCard(w)
	}
	third, err := t.CardThird(w)
	if err != nil {
		return err
	}
	lines, err := w.ReadU32BE(cardLines)
	if err != nil {
		return err
	}
	const stepWait = 20 * time.Millisecond
	first := lines &^ 4
	steps := []cardStep{
		{cardIRQ, 0x3FF, stepWait},
		{cardLines, first, stepWait},
		{cardFIFO, 0, stepWait},
		{cardEnable, 0, stepWait},
		{cardEnable, 7, stepWait},
		{cardLines, third, stepWait},
		{cardBaud, 0xBA7F, stepWait},
		{cardLines, third | 2, stepWait},
		{cardEnable, 0, stepWait},
		{cardEnable, 7, stepWait},
		{cardRecvLRC, 0x3B, stepWait},
		{cardCWT, 9600, stepWait},
		{cardBWT, 0, stepWait},
		{cardIRQMask, 0, stepWait},
		{cardFIFO, 0x0D, 50 * time.Millisecond},
		{cardPower, 1, stepWait},
		{cardLines, third | 6, stepWait},
	}
	return runCardSteps(w, steps)
}

// CardPowerDownFor はターゲットに応じた電源切断を行う。
// 専用列を持つターゲット (torne) はそちらへ委ねる。
func CardPowerDownFor(w *Window, t Target) error {
	if d, ok := t.(cardPowerDowner); ok {
		return d.PowerDownCard(w)
	}
	return CardPowerDown(w)
}

// CardPowerDown は電源切断の 5 段を実行する (dt295_card_power_down)。
func CardPowerDown(w *Window) error {
	const stepWait = 20 * time.Millisecond
	return runCardSteps(w, []cardStep{
		{cardLines, 2, stepWait},
		{cardFIFO, 0, stepWait},
		{cardEnable, 3, stepWait},
		{cardLines, 0, stepWait},
		{cardLines, 8, stepWait},
	})
}

// CardReadATR はリセット後に FIFO へ届く ATR バイト列を読む。
// FIFO の読みは上位 16 ビットが受信バイト数で、バイトは cardRX の
// 読みで 1 つずつ取り出す (torne_card_read と同じ)。
// timeout までに 1 バイトも届かなければエラーにする。
func CardReadATR(w *Window, timeout time.Duration) ([]byte, error) {
	deadline := time.Now().Add(timeout)
	var atr []byte
	for time.Now().Before(deadline) {
		fifo, err := w.ReadU32BE(cardFIFO)
		if err != nil {
			return nil, err
		}
		count := int(fifo >> 16)
		for i := 0; i < count; i++ {
			v, err := w.ReadU32BE(cardRX)
			if err != nil {
				return nil, err
			}
			atr = append(atr, byte(v))
		}
		if len(atr) > 0 {
			// ATR は最大 33 バイト。少し待って残りを集めてから返す
			time.Sleep(50 * time.Millisecond)
			continue
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(atr) == 0 {
		return nil, fmt.Errorf("ATR が届かない (%s 以内)", timeout)
	}
	return atr, nil
}
