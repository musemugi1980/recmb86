// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"encoding/binary"
	"fmt"

	"github.com/musemugi1980/reccommon/usbdev"
)

// GV-MVP/XZ 系 (MB86H58A、チップ窓 MB8AC018) のアドレスと定数。
// 根拠は px4_drv の driver/common/xz (xz_board.c、xz_program.c、
// xz_card.c) と docs/devices/xz.md。FZ と同じチップだが、
// boot0 の版が違い、hook の位置と機材内プログラムの契約
// (郵便受け方式) が異なる。書き込みは 1 回 4 バイトまで
// (64 バイトの書き込みは実機で失敗する) なので、このターゲットの
// 経路は WriteWords / WriteU32BE だけを使う。
const (
	// AddrXZHook は boot0 の hook (8 バイト)。
	AddrXZHook = 0xE9F48
	// AddrXZBody は機材内プログラムの配置 (0xE1000)。
	AddrXZBody = 0xE1000
	// XZBodySave は原状保存の長さ (512 バイト)。
	XZBodySave = 512
	// AddrXZMailbox は本体の領域内の郵便受け (0xE1180)。
	AddrXZMailbox = 0xE1180
	// AddrXZTrigger は起動の書き込み先 (0xE11FC)。
	AddrXZTrigger = 0xE11FC
	// XZTriggerValue は起動書き込みの wValue (アドレス上位
	// (0xE11FC>>8)&0xFF00 = 0x0E00 | マーカ 0x7D)。
	XZTriggerValue = 0x0E7D

	// XZRingBase と XZRingSize は SDRAM のリング (FZ と同じ)。
	XZRingBase = 0x8138EC00
	XZRingSize = 0x30000

	// XZOpPump はリングから bulk IN へ送る操作。
	XZOpPump = 0x11
	// XZOpRead は CPU アドレスの語を読む操作。
	XZOpRead = 0x13
	// XZOpWrite は CPU アドレスへ語を書く操作。
	XZOpWrite = 0x14
)

// xzOrigHook は起動直後の hook の原状バイト。
var xzOrigHook = []byte{0xc4, 0x0d, 0x02, 0xa0, 0xa8, 0x10, 0xe3, 0x0e}

// xzStub は hook に置くジャンプ (ldi:20 #0xE1000, r12; jmp @r12)。
// px4_drv の program_hook と同じバイト列。
var xzStub = []byte{0x9b, 0xec, 0x10, 0x00, 0x97, 0x0c, 0xe3, 0x0e}

// xzSignature は boot0 の署名 (0xE9CE8)。FZ と同じバイト列だが、
// hook の位置が違う版を弾くために、このターゲットでも照合する。
var xzSignature = []byte{0xb4, 0x27, 0x9f, 0x8d, 0x00, 0x0c, 0x46, 0x00}

// xzWindowDefault は窓の即値の既定 (0x00F00000) のバイト列。
var xzWindowDefault = []byte{0x00, 0xf0, 0x00, 0x00}

// XZTarget は GV-MVP/XZ / XZ2 / XZ3 のプロファイル
// (USB ID は 3 機種共通。実機確認は XZ2 のみ)。
type XZTarget struct{}

// NewXZTarget は XZ ターゲットを作る。
func NewXZTarget() *XZTarget { return &XZTarget{} }

func (t *XZTarget) Name() string { return "xz" }

func (t *XZTarget) USBIDs() []usbdev.ID {
	return []usbdev.ID{
		{Vendor: 0x04bb, Product: 0x0530}, // GV-MVP/XZ / XZ2 / XZ3
	}
}

func (t *XZTarget) Chip() string      { return "MB8AC018" }
func (t *XZTarget) StateAddr() uint32 { return AddrState }

func (t *XZTarget) Checks() []Check {
	return []Check{
		{Name: "署名", Addr: AddrSignature, Length: LenSignature, Expect: xzSignature},
		{Name: "窓の即値 (読み)", Addr: 0xE9A2C, Length: 4, Expect: xzWindowDefault},
		{Name: "窓の即値 (書き)", Addr: 0xE9D78, Length: 4, Expect: xzWindowDefault},
		{Name: "フック原状", Addr: AddrXZHook, Length: len(xzOrigHook), Expect: xzOrigHook},
		{Name: "body 域", Addr: AddrXZBody, Length: 256},
	}
}

func (t *XZTarget) Preloads() map[uint32][]byte {
	return map[uint32][]byte{
		AddrChipWindow: []byte("MB8AC018"),
		AddrSignature:  xzSignature,
		0xE9A2C:        xzWindowDefault,
		0xE9D78:        xzWindowDefault,
		AddrXZHook:     xzOrigHook,
	}
}

func (t *XZTarget) BodyAddr() uint32  { return AddrXZBody }
func (t *XZTarget) Body() []byte      { return xzBody }
func (t *XZTarget) BodySaveLen() int  { return XZBodySave }
func (t *XZTarget) HookAddr() uint32  { return AddrXZHook }
func (t *XZTarget) HookSaveLen() int  { return len(xzOrigHook) }
func (t *XZTarget) HasCard() bool     { return true }
func (t *XZTarget) PacketMagic() uint32 {
	// XZ の本体は 64 バイトパケットを使わない (郵便受け方式)。
	// Exchange の翻訳でだけ使う印。
	return 0x585A3836 // 'XZ86'
}

// CardPresent は IRQ のビット 10 単独で判定する (FZ と同じ、
// xz_card_detect の実証値)。
func (t *XZTarget) CardPresent(irq, insertWord uint32) bool {
	return (irq>>cardNoCardBit)&1 != 0
}

// CardThird は 0 固定 (xz_card_reset の実証値。最終段は
// card.go の共通列が third|6 を書く)。
func (t *XZTarget) CardThird(w *Window) (uint32, error) { return 0, nil }

// InstallHook は郵便受けを初期化してから、フックを前半→後半の
// 順に書く。hook の位置は次の書き込み要求自身が通る経路なので、
// 途中状態でも要求を処理できる順序だけを使う (実機で通った
// 順序。復元は逆に後半→前半)。
func (t *XZTarget) InstallHook(w *Window) error {
	if err := w.WriteU32BE(AddrXZMailbox, 0); err != nil {
		return fmt.Errorf("郵便受けの初期化: %w", err)
	}
	if err := w.WriteU32BE(AddrXZMailbox+0x10, XZRingBase); err != nil {
		return fmt.Errorf("郵便受けの初期化: %w", err)
	}
	if err := w.WriteU32BE(AddrXZMailbox+0x14, XZRingBase+XZRingSize); err != nil {
		return fmt.Errorf("郵便受けの初期化: %w", err)
	}
	if err := w.WriteWords(AddrXZHook, xzStub[:4]); err != nil {
		return fmt.Errorf("フック書き (前半): %w", err)
	}
	if err := w.WriteWords(AddrXZHook+4, xzStub[4:]); err != nil {
		return fmt.Errorf("フック書き (後半): %w", err)
	}
	back, err := w.Read(AddrXZHook, len(xzStub))
	if err != nil {
		return fmt.Errorf("フックの読み戻し: %w", err)
	}
	if !bytes.Equal(back, xzStub) {
		return fmt.Errorf("フックの読み戻しが一致しない")
	}
	return nil
}

// RestoreHook はフックへ原状バイトを後半→前半の順に書き戻す。
func (t *XZTarget) RestoreHook(w *Window, orig []byte) error {
	if err := w.WriteWords(AddrXZHook+4, orig[4:]); err != nil {
		return err
	}
	return w.WriteWords(AddrXZHook, orig[:4])
}

// xzRunOp は郵便受けへ引数を置き、起動の書き込みで本体を
// 動かし、結果と応答を読む。count は読み出し操作で
// +0x40 から読む語数 (0 なら読まない)。
func (t *XZTarget) xzRunOp(w *Window, op, arg0, arg1, arg2 uint32, count int) (result, resp1, resp2 uint32, words []byte, err error) {
	fail := func(e error) (uint32, uint32, uint32, []byte, error) {
		return 0, 0, 0, nil, e
	}
	if err := w.WriteU32BE(AddrXZMailbox+0x04, arg0); err != nil {
		return fail(fmt.Errorf("引数0 の書き込み: %w", err))
	}
	if err := w.WriteU32BE(AddrXZMailbox+0x08, arg1); err != nil {
		return fail(fmt.Errorf("引数1 の書き込み: %w", err))
	}
	if err := w.WriteU32BE(AddrXZMailbox+0x0C, arg2); err != nil {
		return fail(fmt.Errorf("引数2 の書き込み: %w", err))
	}
	if err := w.WriteU32BE(AddrXZMailbox+0x20, 0xFFFFFFFF); err != nil {
		return fail(fmt.Errorf("結果の初期化: %w", err))
	}
	if err := w.WriteU32BE(AddrXZMailbox, op); err != nil {
		return fail(fmt.Errorf("操作番号の書き込み: %w", err))
	}
	// 起動の書き込み (データは使われない)。本体は処理を終えて
	// からこの要求へ応答する。
	if _, err := w.ControlOut(XZTriggerValue, uint16(AddrXZTrigger&0xFFFF), []byte{0, 0, 0, 0}); err != nil {
		return fail(fmt.Errorf("起動の書き込み: %w", err))
	}
	reply, err := w.Read(AddrXZMailbox+0x20, 12)
	if err != nil {
		return fail(fmt.Errorf("結果の読み: %w", err))
	}
	result = binary.BigEndian.Uint32(reply[0:])
	resp1 = binary.BigEndian.Uint32(reply[4:])
	resp2 = binary.BigEndian.Uint32(reply[8:])
	if result == 0xFFFFFFFF {
		return fail(fmt.Errorf("本体が応答しなかった (結果が初期値のまま)"))
	}
	if count > 0 {
		words, err = w.Read(AddrXZMailbox+0x40, count*4)
		if err != nil {
			return fail(fmt.Errorf("読み出し語の読み: %w", err))
		}
	}
	return result, resp1, resp2, words, nil
}

// Exchange は共通パケットの操作を郵便受け方式へ翻訳する。
// PING はチップ窓の語の読み出しで代用し、PEEK は読み出し操作、
// PUMP はポンプ操作へ写す。
func (t *XZTarget) Exchange(w *Window, pkt []byte) ([]byte, error) {
	if len(pkt) != PacketSize {
		return nil, fmt.Errorf("パケットは %d バイト (got %d)", PacketSize, len(pkt))
	}
	seq := PacketWord(pkt, 4)
	op := PacketWord(pkt, 8)
	resp := BuildPacket(t, seq, StatusInvalid, 0, 0)
	switch op {
	case OpPing:
		result, _, _, words, err := t.xzRunOp(w, XZOpRead, CPUAddrForWindow(AddrChipWindow), 1, 0, 1)
		if err != nil {
			return nil, err
		}
		binary.BigEndian.PutUint32(resp[8:], result)
		if result == StatusOK {
			binary.BigEndian.PutUint32(resp[12:], 1)
			binary.BigEndian.PutUint32(resp[20:], 1)
			copy(resp[24:], words)
		}
	case OpPeek:
		result, _, _, words, err := t.xzRunOp(w, XZOpRead, PacketWord(pkt, 12), 1, 0, 1)
		if err != nil {
			return nil, err
		}
		binary.BigEndian.PutUint32(resp[8:], result)
		if result == StatusOK {
			copy(resp[24:], words)
		}
	case OpPump:
		result, sent, next, _, err := t.xzRunOp(w, XZOpPump,
			PacketWord(pkt, 12), PacketWord(pkt, 16), PacketWord(pkt, 20), 0)
		if err != nil {
			return nil, err
		}
		binary.BigEndian.PutUint32(resp[8:], result)
		binary.BigEndian.PutUint32(resp[12:], sent)
		binary.BigEndian.PutUint32(resp[16:], next)
	}
	return resp, nil
}
