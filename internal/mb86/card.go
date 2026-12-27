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

// CardDetect はカードの挿入を端子と IRQ の XOR で判定する
// (dt295_card_detect と同じ)。
func CardDetect(w *Window) (bool, error) {
	irq, err := w.ReadU32BE(cardIRQ)
	if err != nil {
		return false, err
	}
	insert, err := w.ReadU32BE(pinWordInsert)
	if err != nil {
		return false, err
	}
	return ((irq>>cardNoCardBit)^(insert>>24))&1 != 0, nil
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

// CardReset は電源投入とリセットの 17 段を実行する
// (dt295_card_reset と同じ並びと待ち)。
func CardReset(w *Window) error {
	polarityWord, err := w.ReadU32BE(pinWordPolarity)
	if err != nil {
		return err
	}
	insertWord, err := w.ReadU32BE(pinWordInsert)
	if err != nil {
		return err
	}
	otherWord, err := w.ReadU32BE(pinWordOther)
	if err != nil {
		return err
	}
	lines, err := w.ReadU32BE(cardLines)
	if err != nil {
		return err
	}
	polarity := polarityWord & 0xFF
	insert := insertWord >> 24
	other := (otherWord >> 8) & 0xFF
	if polarity > 1 || insert > 1 || other > 1 {
		return fmt.Errorf("カード端子の値が範囲外 (極性 %d、挿入 %d、第3 %d)", polarity, insert, other)
	}
	if polarity == 1 && insert == 1 && other == 0 {
		return fmt.Errorf("カード端子の組み合わせが未対応 (極性 1、挿入 1、第3 0)")
	}
	const stepWait = 20 * time.Millisecond
	first := lines &^ 4
	var third uint32
	if polarity == 0 {
		third = 8
	}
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
