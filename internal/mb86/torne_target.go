// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/musemugi1980/reccommon/usbdev"
)

// torne (CECH-ZD1、MB86H47A、チップ窓 MB8AC018) のアドレスと定数。
// boot0 は dione 系だが FZ / XZ とは版が違い、ハンドラの配置が
// ずれている。実機 (054c:04b2) から読んだ boot0 ダンプの解析で
// 特定した: OUT ハンドラは 0xE9DA2 からで、作業領域 0xC4600 の
// +0x40 (wValue 下位) / +0x44 (アドレス) / +0x48 (長さ) へ
// XZ と同じ並びで格納し、共通データ段入口を全ての OUT 転送が通る。フックはその入口の
// アドレス変換の直前の 8 バイトに置く (この位置を通るのは
// 0xBC の OUT 転送だけ)。起動でない書き込みは置き換えた
// 命令を本体が再現して 0xE9E10 へ戻る。起動のときはハンドラの完了列
// 0xEA062 へ跳んで要求を終える。契約 (郵便受け方式) と配置は
// XZ と同じ (本体 0xE1000、郵便受け 0xE1180、起動 0xE11FC)。
// 根拠は px4_drv の driver/common/torne (torne_bridge.c、
// torne_card.c) と自前の boot0 解析。
const (
	// AddrTorneHook は boot0 の hook (8 バイト)。
	AddrTorneHook = 0xE9E08
	// AddrTorneBody は機材内プログラムの配置 (0xE1000)。
	AddrTorneBody = 0xE1000
	// TorneBodySave は原状保存の長さ (512 バイト)。
	TorneBodySave = 512
	// AddrTorneMailbox は本体の領域内の郵便受け (0xE1180)。
	AddrTorneMailbox = 0xE1180
	// AddrTorneTrigger は起動の書き込み先 (0xE11FC)。
	AddrTorneTrigger = 0xE11FC
	// TorneTriggerValue は起動書き込みの wValue
	// ((0xE11FC>>8)&0xFF00 = 0x0E00 | マーカ 0x7D)。
	TorneTriggerValue = 0x0E7D

	// TorneRingBase と TorneRingSize は SDRAM のリング
	// (torne_bridge の stream 設定と同じ)。
	TorneRingBase = 0x80AE4000 // CPU から見たリング先頭 (バス側は 0xAE4000)
	TorneRingSize = 0x600000

	// torne の操作番号は XZ と同じ。
	TorneOpPump  = XZOpPump
	TorneOpRead  = XZOpRead
	TorneOpWrite = XZOpWrite
)

// torneOrigHook は起動直後の hook の原状バイト
// (ldi:8 0x44, r13; ld @(r13,r10), r4; ldi:20 0x80000, r0)。
// フック位置の条件: 4 バイト境界 (この boot0 の IN 転送は
// 開始アドレスを 4 バイト境界へ切り捨てるため、2 バイト
// ずれた位置の読みは化ける。実機で確認) であることと、
// 前半だけ書いた中間状態でも次の書き込みが通ること
// (データ段入口 0xE9E34 は後半の and が未初期化の r1 を
// 使うため不可だった。実機で確認)。
var torneOrigHook = []byte{0xc4, 0x4d, 0x00, 0xa4, 0x9b, 0x80, 0x00, 0x00}

// torneStub は hook に置くジャンプ (ldi:20 #0xE1000, r12; jmp @r12)。
var torneStub = []byte{0x9b, 0xec, 0x10, 0x00, 0x97, 0x0c, 0xe3, 0x0e}

// torneSignature は boot0 の格納ヘルパ内の署名 (0xE9D94)。
// バイト列は FZ / XZ の署名と同じだが、置かれている位置が違う。
var torneSignature = []byte{0xb4, 0x27, 0x9f, 0x8d, 0x00, 0x0c, 0x46, 0x00}

// torneWindowDefault は窓の即値の既定 (0x00F00000) のバイト列。
var torneWindowDefault = []byte{0x00, 0xf0, 0x00, 0x00}

// TorneTarget は torne CECH-ZD1 のプロファイル。
type TorneTarget struct{}

// NewTorneTarget は torne ターゲットを作る。
func NewTorneTarget() *TorneTarget { return &TorneTarget{} }

func (t *TorneTarget) Name() string { return "torne" }

func (t *TorneTarget) USBIDs() []usbdev.ID {
	return []usbdev.ID{
		{Vendor: 0x054c, Product: 0x04b2}, // torne CECH-ZD1
	}
}

func (t *TorneTarget) Chip() string      { return "MB8AC018" }
func (t *TorneTarget) StateAddr() uint32 { return AddrState }

func (t *TorneTarget) Checks() []Check {
	return []Check{
		{Name: "署名", Addr: 0xE9D94, Length: len(torneSignature), Expect: torneSignature},
		{Name: "窓の即値 (読み)", Addr: 0xE9AD8, Length: 4, Expect: torneWindowDefault},
		{Name: "窓の即値 (書き)", Addr: 0xE9E24, Length: 4, Expect: torneWindowDefault},
		{Name: "フック原状", Addr: AddrTorneHook, Length: len(torneOrigHook), Expect: torneOrigHook},
		{Name: "body 域", Addr: AddrTorneBody, Length: 256},
	}
}

func (t *TorneTarget) Preloads() map[uint32][]byte {
	return map[uint32][]byte{
		AddrChipWindow: []byte("MB8AC018"),
		0xE9D94:        torneSignature,
		0xE9AD8:        torneWindowDefault,
		0xE9E24:        torneWindowDefault,
		AddrTorneHook:  torneOrigHook,
	}
}

func (t *TorneTarget) BodyAddr() uint32  { return AddrTorneBody }
func (t *TorneTarget) Body() []byte      { return torneBody }
func (t *TorneTarget) BodySaveLen() int  { return TorneBodySave }
func (t *TorneTarget) HookAddr() uint32  { return AddrTorneHook }
func (t *TorneTarget) HookSaveLen() int  { return len(torneOrigHook) }
func (t *TorneTarget) HasCard() bool     { return true }
func (t *TorneTarget) PacketMagic() uint32 {
	// torne の本体は 64 バイトパケットを使わない (郵便受け方式)。
	// Exchange の翻訳でだけ使う印。
	return 0x54523836 // 'TR86'
}

// CardPresent は IRQ のビット 10 が立っていないときに挿入と
// 判定する (torne_card_detect の実証値。FZ / XZ とは極性が逆)。
func (t *TorneTarget) CardPresent(irq, insertWord uint32) bool {
	return (irq>>cardNoCardBit)&1 == 0
}

// CardThird は torne では使わない (専用のリセット列を持つ)。
func (t *TorneTarget) CardThird(w *Window) (uint32, error) { return 0, nil }

// torneUpdateBits はレジスターの一部ビットだけを読み→計算→
// 書きで更新する (torne_card の update_bits)。
func torneUpdateBits(w *Window, addr, mask, value uint32) error {
	cur, err := w.ReadU32BE(addr)
	if err != nil {
		return err
	}
	return w.WriteU32BE(addr, (cur &^ mask)|value)
}

// tornePowerDownRegisters は torne_card の power_down_registers。
func tornePowerDownRegisters(w *Window) error {
	steps := []func() error{
		func() error { return torneUpdateBits(w, cardLines, 4, 0) },
		func() error { return w.WriteU32BE(cardFIFO, 0) },
		func() error { return torneUpdateBits(w, cardEnable, 4, 0) },
		func() error { return torneUpdateBits(w, cardLines, 0xA, 0) },
		func() error { return w.WriteU32BE(cardIRQMask, 1) },
		func() error { return w.WriteU32BE(cardPower, 0) },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	return nil
}

// ResetCard は torne_card_reset の列 (電源停止 → 投入 → リセット
// 解除)。共通列とは並びも LINES の扱い (部分更新) も違うため、
// このターゲット専用に実装する。
func (t *TorneTarget) ResetCard(w *Window) error {
	if err := tornePowerDownRegisters(w); err != nil {
		return err
	}
	time.Sleep(10 * time.Millisecond)
	steps := []func() error{
		func() error { return w.WriteU32BE(cardIRQ, 0x3FF) },
		func() error { return w.WriteU32BE(cardPower, 1) },
		func() error { return torneUpdateBits(w, cardLines, 4, 0) },
		func() error { return w.WriteU32BE(cardFIFO, 0) },
		func() error { return w.WriteU32BE(cardEnable, 0) },
		func() error { return w.WriteU32BE(cardEnable, 7) },
		func() error { return torneUpdateBits(w, cardLines, 0, 8) },
		func() error { return w.WriteU32BE(cardBaud, 0xBA7F) },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	time.Sleep(2 * time.Millisecond)
	steps = []func() error{
		func() error { return torneUpdateBits(w, cardLines, 0, 2) },
		func() error { return w.WriteU32BE(cardRecvLRC, 0x3B) },
		func() error { return w.WriteU32BE(cardCWT, 9600) },
		func() error { return w.WriteU32BE(cardBWT, 0) },
		func() error { return w.WriteU32BE(cardIRQMask, 0x1FF) },
	}
	for _, s := range steps {
		if err := s(); err != nil {
			return err
		}
	}
	time.Sleep(1 * time.Millisecond)
	return torneUpdateBits(w, cardLines, 0, 4)
}

// PowerDownCard は torne_card の電源停止列。
func (t *TorneTarget) PowerDownCard(w *Window) error {
	return tornePowerDownRegisters(w)
}

// InstallHook は郵便受けを初期化してから、フックを前半→後半の
// 順に書く (XZ と同じ作法)。
func (t *TorneTarget) InstallHook(w *Window) error {
	if err := w.WriteU32BE(AddrTorneMailbox, 0); err != nil {
		return fmt.Errorf("郵便受けの初期化: %w", err)
	}
	if err := w.WriteU32BE(AddrTorneMailbox+0x10, TorneRingBase); err != nil {
		return fmt.Errorf("郵便受けの初期化: %w", err)
	}
	if err := w.WriteU32BE(AddrTorneMailbox+0x14, TorneRingBase+TorneRingSize); err != nil {
		return fmt.Errorf("郵便受けの初期化: %w", err)
	}
	if err := w.WriteWords(AddrTorneHook, torneStub[:4]); err != nil {
		return fmt.Errorf("フック書き (前半): %w", err)
	}
	if err := w.WriteWords(AddrTorneHook+4, torneStub[4:]); err != nil {
		return fmt.Errorf("フック書き (後半): %w", err)
	}
	back, err := w.Read(AddrTorneHook, len(torneStub))
	if err != nil {
		return fmt.Errorf("フックの読み戻し: %w", err)
	}
	if !bytes.Equal(back, torneStub) {
		return fmt.Errorf("フックの読み戻しが一致しない")
	}
	return nil
}

// RestoreHook はフックへ原状バイトを後半→前半の順に書き戻す。
func (t *TorneTarget) RestoreHook(w *Window, orig []byte) error {
	if err := w.WriteWords(AddrTorneHook+4, orig[4:]); err != nil {
		return err
	}
	return w.WriteWords(AddrTorneHook, orig[:4])
}

// torneRunOp は郵便受けへ引数を置き、起動の書き込みで本体を
// 動かし、結果と応答を読む (XZ の xzRunOp と同じ流れ)。
func (t *TorneTarget) torneRunOp(w *Window, op, arg0, arg1, arg2 uint32, count int) (result, resp1, resp2 uint32, words []byte, err error) {
	fail := func(e error) (uint32, uint32, uint32, []byte, error) {
		return 0, 0, 0, nil, e
	}
	if err := w.WriteU32BE(AddrTorneMailbox+0x04, arg0); err != nil {
		return fail(fmt.Errorf("引数0 の書き込み: %w", err))
	}
	if err := w.WriteU32BE(AddrTorneMailbox+0x08, arg1); err != nil {
		return fail(fmt.Errorf("引数1 の書き込み: %w", err))
	}
	if err := w.WriteU32BE(AddrTorneMailbox+0x0C, arg2); err != nil {
		return fail(fmt.Errorf("引数2 の書き込み: %w", err))
	}
	if err := w.WriteU32BE(AddrTorneMailbox+0x20, 0xFFFFFFFF); err != nil {
		return fail(fmt.Errorf("結果の初期化: %w", err))
	}
	if err := w.WriteU32BE(AddrTorneMailbox, op); err != nil {
		return fail(fmt.Errorf("操作番号の書き込み: %w", err))
	}
	if _, err := w.ControlOut(TorneTriggerValue, uint16(AddrTorneTrigger&0xFFFF), []byte{0, 0, 0, 0}); err != nil {
		return fail(fmt.Errorf("起動の書き込み: %w", err))
	}
	reply, err := w.Read(AddrTorneMailbox+0x20, 12)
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
		words, err = w.Read(AddrTorneMailbox+0x40, count*4)
		if err != nil {
			return fail(fmt.Errorf("読み出し語の読み: %w", err))
		}
	}
	return result, resp1, resp2, words, nil
}

// Exchange は共通パケットの操作を郵便受け方式へ翻訳する
// (XZ の Exchange と同じ写し方)。
func (t *TorneTarget) Exchange(w *Window, pkt []byte) ([]byte, error) {
	if len(pkt) != PacketSize {
		return nil, fmt.Errorf("パケットは %d バイト (got %d)", PacketSize, len(pkt))
	}
	seq := PacketWord(pkt, 4)
	op := PacketWord(pkt, 8)
	resp := BuildPacket(t, seq, StatusInvalid, 0, 0)
	switch op {
	case OpPing:
		result, _, _, words, err := t.torneRunOp(w, TorneOpRead, CPUAddrForWindow(AddrChipWindow), 1, 0, 1)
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
		result, _, _, words, err := t.torneRunOp(w, TorneOpRead, PacketWord(pkt, 12), 1, 0, 1)
		if err != nil {
			return nil, err
		}
		binary.BigEndian.PutUint32(resp[8:], result)
		if result == StatusOK {
			copy(resp[24:], words)
		}
	case OpPump:
		result, sent, next, _, err := t.torneRunOp(w, TorneOpPump,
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
