// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"encoding/binary"
	"testing"

	"github.com/musemugi1980/reccommon/usbdev"
)

// cardMock はカードレジスター域だけを持つ Mock を作る。
func cardMock(regs map[uint32]uint32) *usbdev.Mock {
	m := &usbdev.Mock{}
	m.Handler = func(c usbdev.ControlCall) ([]byte, error) {
		addr := uint32(c.Value&0xFF00)<<8 | uint32(c.Index)
		switch c.RequestType {
		case rtWindowIn:
			out := make([]byte, len(c.Data))
			for i := 0; i+4 <= len(c.Data); i += 4 {
				binary.BigEndian.PutUint32(out[i:], regs[addr+uint32(i)])
			}
			return out, nil
		case rtWindowOut:
			for i := 0; i+4 <= len(c.Data); i += 4 {
				regs[addr+uint32(i)] = binary.BigEndian.Uint32(c.Data[i:])
			}
			return c.Data, nil
		}
		return nil, nil
	}
	return m
}

// 検出の XOR 判定を確認する。
func TestCardDetect(t *testing.T) {
	// 挿入端子 (上位バイト) = 1、IRQ の NO_CARD ビット = 0 → あり
	regs := map[uint32]uint32{pinWordInsert: 0x01000000, cardIRQ: 0}
	present, err := CardDetect(NewWindow(cardMock(regs)), NewDT295Target())
	if err != nil {
		t.Fatal(err)
	}
	if !present {
		t.Fatal("挿入ありのはず")
	}
	// 両方 1 → なし
	regs[cardIRQ] = 1 << cardNoCardBit
	present, err = CardDetect(NewWindow(cardMock(regs)), NewDT295Target())
	if err != nil {
		t.Fatal(err)
	}
	if present {
		t.Fatal("挿入なしのはず")
	}
}

// FZ の検出は IRQ ビット 10 単独、third は 0 固定。
func TestCardFZProfile(t *testing.T) {
	fz := NewFZTarget(FZDefaultBodyAddr)
	if !fz.CardPresent(1<<cardNoCardBit, 0) {
		t.Fatal("ビット 10 が立っていれば挿入ありのはず")
	}
	if fz.CardPresent(0, 0) {
		t.Fatal("ビット 10 がなければ挿入なしのはず")
	}
	third, err := fz.CardThird(nil)
	if err != nil || third != 0 {
		t.Fatalf("third = %d, %v (want 0)", third, err)
	}
	// リセット列の LINES の値が third=0 の組になること
	regs := map[uint32]uint32{cardLines: 0xFFFF}
	m := cardMock(regs)
	if err := CardReset(NewWindow(m), fz); err != nil {
		t.Fatal(err)
	}
	var lines []uint32
	for _, c := range m.Calls {
		if c.RequestType != rtWindowOut {
			continue
		}
		addr := uint32(c.Value&0xFF00)<<8 | uint32(c.Index)
		if addr == cardLines {
			lines = append(lines, binary.BigEndian.Uint32(c.Data))
		}
	}
	want := []uint32{0xFFFF &^ 4, 0, 2, 6}
	if len(lines) != len(want) {
		t.Fatalf("LINES 書き %v (want %v)", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("LINES %d 回目: got %d want %d", i, lines[i], want[i])
		}
	}
}

// リセットの段取りが dt295_card_reset の並びどおりに書かれること。
func TestCardResetSteps(t *testing.T) {
	regs := map[uint32]uint32{
		pinWordPolarity: 0, pinWordInsert: 0x01000000, pinWordOther: 0, cardLines: 0xFFFF,
	}
	m := cardMock(regs)
	if err := CardReset(NewWindow(m), NewDT295Target()); err != nil {
		t.Fatal(err)
	}
	// 書きの並びを (アドレス, 値) で取り出す
	type wv struct {
		addr, val uint32
	}
	var got []wv
	for _, c := range m.Calls {
		if c.RequestType != rtWindowOut {
			continue
		}
		addr := uint32(c.Value&0xFF00)<<8 | uint32(c.Index)
		got = append(got, wv{addr, binary.BigEndian.Uint32(c.Data)})
	}
	want := []wv{
		{cardIRQ, 0x3FF},
		{cardLines, 0xFFFF &^ 4}, // first = lines & ~4
		{cardFIFO, 0},
		{cardEnable, 0},
		{cardEnable, 7},
		{cardLines, 8}, // polarity 0 → third = 8
		{cardBaud, 0xBA7F},
		{cardLines, 8 | 2},
		{cardEnable, 0},
		{cardEnable, 7},
		{cardRecvLRC, 0x3B},
		{cardCWT, 9600},
		{cardBWT, 0},
		{cardIRQMask, 0},
		{cardFIFO, 0x0D},
		{cardPower, 1},
		{cardLines, 8 | 6},
	}
	if len(got) != len(want) {
		t.Fatalf("書きは %d 回のはず (got %d): %v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%d 段目: got %+v want %+v", i, got[i], want[i])
		}
	}
}
