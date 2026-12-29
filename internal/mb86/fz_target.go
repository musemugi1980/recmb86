// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"fmt"

	"github.com/musemugi1980/reccommon/usbdev"
)

// FZTarget は GV-MVP/FZ 系 (MB86H57A) のプロファイル。
// 設計は gateway 設計解析 §4.2 主案 A。
type FZTarget struct {
	bodyAddr uint32
}

// NewFZTarget は body 配置アドレスを指定して FZ ターゲットを作る。
func NewFZTarget(bodyAddr uint32) *FZTarget { return &FZTarget{bodyAddr: bodyAddr} }

func (t *FZTarget) Name() string { return "fz" }

func (t *FZTarget) USBIDs() []usbdev.ID {
	return []usbdev.ID{
		{Vendor: 0x04bb, Product: 0x0533}, // GV-MVP/FZ
		{Vendor: 0x04bb, Product: 0x0539}, // GV-MVP/FZ/WH
		{Vendor: 0x04bb, Product: 0x053e}, // GV-MVP/FZ-LO
		{Vendor: 0x04bb, Product: 0x053d}, // GV-DTX051
		{Vendor: 0x04bb, Product: 0x053a}, // GV-M2TV (boot0 が FZ と同一バイト列であることを実機ダンプで確認 2026-12-29)
	}
}

func (t *FZTarget) Chip() string     { return "MB8AC018" }
func (t *FZTarget) StateAddr() uint32 { return AddrState }

func (t *FZTarget) Checks() []Check {
	must := func(addr uint32, length int) []byte {
		b, _ := DumpBytes(addr, length)
		return b
	}
	return []Check{
		{Name: "フック窓 (主案)", Addr: AddrHook, Length: LenHook, Expect: must(AddrHook, LenHook)},
		{Name: "署名", Addr: AddrSignature, Length: LenSignature, Expect: must(AddrSignature, LenSignature)},
		{Name: "XZ body 域", Addr: AddrBodyXZ, Length: CapBodyXZ, Expect: must(AddrBodyXZ, CapBodyXZ)},
		{Name: "body 候補 0xEB000", Addr: AddrBodyCandidate, Length: 256},
		{Name: "制御ブロック", Addr: AddrCtrlBlock, Length: 80},
	}
}

func (t *FZTarget) Preloads() map[uint32][]byte {
	return map[uint32][]byte{
		AddrChipWindow: []byte("MB8AC018"),
		Boot0Base:      Boot0Dump(),
	}
}

func (t *FZTarget) BodyAddr() uint32  { return t.bodyAddr }
func (t *FZTarget) Body() []byte      { return fzBody }
func (t *FZTarget) BodySaveLen() int  { return len(fzBody) }
func (t *FZTarget) HookAddr() uint32  { return AddrHook }
func (t *FZTarget) HookSaveLen() int  { return LenHook }
func (t *FZTarget) PacketMagic() uint32 { return PacketMagicFZ }
func (t *FZTarget) HasCard() bool       { return true }

// CardPresent は IRQ のビット 10 単独で判定する
// (MB8AC018 系の xz_card_detect と同じ。GV-DTX051 で実証)。
func (t *FZTarget) CardPresent(irq, insertWord uint32) bool {
	return (irq>>cardNoCardBit)&1 != 0
}

// CardThird は 0 固定。MB8AC018 系では途中の LINES の値が 0 で
// ATR が成立する (xz_card の実証値。GV-DTX051 で再確認)。
// 端子語のアドレスはこの系統では使わない。
func (t *FZTarget) CardThird(w *Window) (uint32, error) { return 0, nil }

// nop は FR30 の NOP 命令 (0x9fa0)。
var nop = []byte{0x9f, 0xa0}

// hookPatch はスタブ (6 バイト) + NOP 埋めでフック窓全体の
// パッチバイト列を作る。
func hookPatch(stub []byte) ([]byte, error) {
	if len(stub) > LenHook {
		return nil, fmt.Errorf("スタブ %d バイトがフック窓 %d バイトを超える", len(stub), LenHook)
	}
	patch := make([]byte, 0, LenHook)
	patch = append(patch, stub...)
	for len(patch) < LenHook {
		patch = append(patch, nop...)
	}
	if len(patch) != LenHook {
		return nil, fmt.Errorf("パッチ長 %d がフック窓と合わない", len(patch))
	}
	return patch, nil
}

// InstallHook はフック窓へパッチを末尾側から 4 バイト単位で書く。
// 設置途中の IN 転送が半端なフックに当たらないための順序。
func (t *FZTarget) InstallHook(w *Window) error {
	patch, err := hookPatch(fzStub)
	if err != nil {
		return err
	}
	for off := LenHook - 4; off >= 0; off -= 4 {
		if err := w.WriteWords(AddrHook+uint32(off), patch[off:off+4]); err != nil {
			return fmt.Errorf("フック書き (オフセット %d): %w", off, err)
		}
	}
	back, err := w.Read(AddrHook, LenHook)
	if err != nil {
		return fmt.Errorf("フックの読み戻し: %w", err)
	}
	if !bytes.Equal(back, patch) {
		return fmt.Errorf("フックの読み戻しが一致しない")
	}
	return nil
}

// RestoreHook はフック窓へ原状バイトを書き戻す。
func (t *FZTarget) RestoreHook(w *Window, orig []byte) error {
	return w.WriteWords(AddrHook, orig)
}

// Exchange はパケットを制御ブロック (staging) へ語順を逆にして
// (magic が最後に届く) 書き、対象アドレス = 制御ブロックの IN 読みで
// ディスパッチを起動し、応答 64 バイトを返す。
func (t *FZTarget) Exchange(w *Window, pkt []byte) ([]byte, error) {
	if len(pkt) != PacketSize {
		return nil, fmt.Errorf("パケットは %d バイト (got %d)", PacketSize, len(pkt))
	}
	for off := PacketSize - 4; off >= 0; off -= 4 {
		if err := w.WriteWords(AddrCtrlBlock+uint32(off), pkt[off:off+4]); err != nil {
			return nil, fmt.Errorf("パケット書き (オフセット %d): %w", off, err)
		}
	}
	resp, err := w.Read(AddrCtrlBlock, PacketSize)
	if err != nil {
		return nil, fmt.Errorf("応答読み: %w", err)
	}
	return resp, nil
}
