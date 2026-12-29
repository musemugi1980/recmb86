// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"fmt"

	"github.com/musemugi1980/reccommon/usbdev"
)

// PIX-DT295 / PIX-DT195 (MB86M01、チップ窓 MB8AC031) のアドレスと
// 定数。根拠は px4_drv の driver/common/dt295 (dt295_program.c、
// dt295_board.c) と tools/fr30/dt295_pump.s。
const (
	// AddrDT295Hook は boot0 の hook (8 バイト)。
	AddrDT295Hook = 0xEA6FC
	// AddrDT295Body は機材内プログラムの配置 (0xE1000)。
	AddrDT295Body = 0xE1000
	// DT295BodySave は原状保存の長さ (512 バイト)。
	DT295BodySave = 512
	// AddrDT295Staging は要求と応答が通る場所 (0xC4620)。
	AddrDT295Staging = 0xC4620
	// DT295MarkerValue は要求 OUT の wValue (アドレス上位 0x0C00 |
	// マーカ 0x7D)。
	DT295MarkerValue = 0x0C7D
	// PacketMagicDT295 はパケット先頭語 'DNT1'。
	PacketMagicDT295 = 0x444E5431
)

// dt295OrigHook は起動直後の hook の原状バイト。
var dt295OrigHook = []byte{0xc4, 0x6d, 0x02, 0xb0, 0xa8, 0x10, 0xe3, 0x2b}

// DT295Target は PIX-DT295 / PIX-DT195 のプロファイル。
type DT295Target struct{}

// NewDT295Target は DT295 ターゲットを作る。
func NewDT295Target() *DT295Target { return &DT295Target{} }

func (t *DT295Target) Name() string { return "dt295" }

func (t *DT295Target) USBIDs() []usbdev.ID {
	// Rev.01 と Rev.02 の違いは USB の製品 ID だけで、扱いは同じ
	// (px4_drv docs/devices/dt295.md)。DT195 も boot0 の契約が
	// DT295 と一致する実測があるため、同じターゲットで扱う。
	return []usbdev.ID{
		{Vendor: 0x06b8, Product: 0x103b}, // PIX-DT295 Rev.01
		{Vendor: 0x06b8, Product: 0x105c}, // PIX-DT295 Rev.02
		{Vendor: 0x06b8, Product: 0x103a}, // PIX-DT195 (同じ仕組み)
		{Vendor: 0x04bb, Product: 0x0544}, // GV-MVP/AZ (チップ窓 MB8AC031 とフック原状が DT295 と一致することを実機で確認 2026-12-29。フロントエンドは未確認)
	}
}

func (t *DT295Target) Chip() string      { return "MB8AC031" }
func (t *DT295Target) StateAddr() uint32 { return AddrState }

func (t *DT295Target) Checks() []Check {
	return []Check{
		{Name: "フック原状", Addr: AddrDT295Hook, Length: len(dt295OrigHook), Expect: dt295OrigHook},
		{Name: "body 域", Addr: AddrDT295Body, Length: 256},
		{Name: "staging", Addr: AddrDT295Staging, Length: 16},
	}
}

func (t *DT295Target) Preloads() map[uint32][]byte {
	return map[uint32][]byte{
		AddrChipWindow: []byte("MB8AC031"),
		AddrDT295Hook:  dt295OrigHook,
	}
}

func (t *DT295Target) BodyAddr() uint32    { return AddrDT295Body }
func (t *DT295Target) Body() []byte        { return dt295Body }
func (t *DT295Target) BodySaveLen() int    { return DT295BodySave }
func (t *DT295Target) HookAddr() uint32    { return AddrDT295Hook }
func (t *DT295Target) HookSaveLen() int    { return len(dt295OrigHook) }
func (t *DT295Target) PacketMagic() uint32 { return PacketMagicDT295 }
func (t *DT295Target) HasCard() bool       { return true }

// CardPresent は IRQ の NO_CARD ビットと挿入端子の XOR で判定する
// (dt295_card_detect と同じ)。
func (t *DT295Target) CardPresent(irq, insertWord uint32) bool {
	return ((irq>>cardNoCardBit)^(insertWord>>24))&1 != 0
}

// CardThird は端子語 (極性・挿入・第 3) を読み、範囲と組み合わせを
// 検査したうえで、極性 0 なら 8、1 なら 0 を返す
// (dt295_card_reset の前段と同じ)。
func (t *DT295Target) CardThird(w *Window) (uint32, error) {
	polarityWord, err := w.ReadU32BE(pinWordPolarity)
	if err != nil {
		return 0, err
	}
	insertWord, err := w.ReadU32BE(pinWordInsert)
	if err != nil {
		return 0, err
	}
	otherWord, err := w.ReadU32BE(pinWordOther)
	if err != nil {
		return 0, err
	}
	polarity := polarityWord & 0xFF
	insert := insertWord >> 24
	other := (otherWord >> 8) & 0xFF
	if polarity > 1 || insert > 1 || other > 1 {
		return 0, fmt.Errorf("カード端子の値が範囲外 (極性 %d、挿入 %d、第3 %d)", polarity, insert, other)
	}
	if polarity == 1 && insert == 1 && other == 0 {
		return 0, fmt.Errorf("カード端子の組み合わせが未対応 (極性 1、挿入 1、第3 0)")
	}
	if polarity == 0 {
		return 8, nil
	}
	return 0, nil
}

// InstallHook はフック 8 バイトを 1 回の転送で書く
// (DT295 の hook は 8 バイトを 1 回の要求で書ける、と実証済み)。
func (t *DT295Target) InstallHook(w *Window) error {
	if err := w.WriteOnce(AddrDT295Hook, dt295Stub); err != nil {
		return fmt.Errorf("フック書き: %w", err)
	}
	back, err := w.Read(AddrDT295Hook, len(dt295Stub))
	if err != nil {
		return fmt.Errorf("フックの読み戻し: %w", err)
	}
	if !bytes.Equal(back, dt295Stub) {
		return fmt.Errorf("フックの読み戻しが一致しない")
	}
	return nil
}

// RestoreHook はフックへ原状バイトを 1 回の転送で書き戻す。
func (t *DT295Target) RestoreHook(w *Window, orig []byte) error {
	return w.WriteOnce(AddrDT295Hook, orig)
}

// Exchange は要求をマーカ付き OUT (wValue 下位 0x7D) で staging へ
// 書き、staging の IN 読みで応答を返す。px4_drv の
// dt295_prog_pump と同じ手順で、要求と応答の組の間に他の
// 制御転送を挟まない。
func (t *DT295Target) Exchange(w *Window, pkt []byte) ([]byte, error) {
	if len(pkt) != PacketSize {
		return nil, fmt.Errorf("パケットは %d バイト (got %d)", PacketSize, len(pkt))
	}
	if _, err := w.ControlOut(DT295MarkerValue, uint16(AddrDT295Staging&0xFFFF), pkt); err != nil {
		return nil, fmt.Errorf("要求書き: %w", err)
	}
	resp, err := w.Read(AddrDT295Staging, PacketSize)
	if err != nil {
		return nil, fmt.Errorf("応答読み: %w", err)
	}
	return resp, nil
}
