// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"fmt"

	"github.com/musemugi1980/reccommon/usbdev"
)

// Check は起動直後状態の照合項目 1 件。Expect が nil でない領域は
// ダンプや既知バイトとの一致を要求し、nil の領域は表示だけ。
type Check struct {
	Name   string
	Addr   uint32
	Length int
	Expect []byte
}

// Target は機種 1 件のプロファイル。新しい機種は、この
// インターフェースを満たす型と body のアセンブリソースを追加し、
// Targets へ登録すれば、probe / stage / hooktest の流れを
// そのまま使える。
type Target interface {
	// Name は --target で使う短い名前 ("fz"、"dt295")。
	Name() string
	// USBIDs は対象の USB ID 一覧。
	USBIDs() []usbdev.ID
	// Chip はチップ窓 (0x80000) に期待する識別文字列。
	Chip() string
	// StateAddr は状態語のアドレス。
	StateAddr() uint32
	// Checks は起動直後状態の照合項目。
	Checks() []Check
	// Preloads はフェイク機器のメモリモデルへ置く初期内容。
	Preloads() map[uint32][]byte

	// BodyAddr は body の配置アドレス。
	BodyAddr() uint32
	// Body は導入する機材内プログラム。
	Body() []byte
	// BodySaveLen は原状保存する長さ (Body より大きいことがある)。
	BodySaveLen() int
	// HookAddr と HookSaveLen はフック窓の位置と保存長。
	HookAddr() uint32
	HookSaveLen() int
	// InstallHook は機種の作法でフックを導入する。
	InstallHook(w *Window) error
	// RestoreHook は保存した原状バイトでフックを戻す。
	RestoreHook(w *Window, orig []byte) error

	// HasCard は内蔵カードリーダーを持つか (card コマンドの対象か)。
	HasCard() bool
	// CardPresent はカード IRQ 語と挿入端子語から挿入を判定する。
	// 判定式は系統で違う (dt295 は XOR、fz はビット単独)。
	CardPresent(irq, insertWord uint32) bool
	// CardThird はリセット列の途中で LINES へ書く値 (third) を決める。
	// dt295 は端子語から導出し、fz は 0 固定 (MB8AC018 系の実証値)。
	CardThird(w *Window) (uint32, error)

	// PacketMagic はパケット先頭語。
	PacketMagic() uint32
	// Exchange はパケットを 1 往復させる (機種の合図の作法で)。
	Exchange(w *Window, pkt []byte) ([]byte, error)
}

// Targets は登録済みの全ターゲット。
var Targets []Target

func init() {
	Targets = []Target{
		NewFZTarget(FZDefaultBodyAddr),
		NewDT295Target(),
		NewXZTarget(),
		NewTorneTarget(),
	}
}

// FindTarget は名前からターゲットを探す。
func FindTarget(name string) (Target, error) {
	for _, t := range Targets {
		if t.Name() == name {
			return t, nil
		}
	}
	return nil, fmt.Errorf("不明なターゲット %q", name)
}

// TargetForID は USB ID からターゲットを探す。
func TargetForID(id usbdev.ID) Target {
	for _, t := range Targets {
		for _, tid := range t.USBIDs() {
			if tid == id {
				return t
			}
		}
	}
	return nil
}

// ProbeResult は照合 1 件の結果。
type ProbeResult struct {
	Check Check
	Data  []byte
	Match bool // Expect があるときだけ意味がある
	Err   error
}

// Probe は読み取りだけの確認結果。
type Probe struct {
	Target  Target
	Chip    string
	State   uint16
	Results []ProbeResult
}

// RunProbe は窓から読み取りだけを行い、ターゲットの照合項目と比べる。
func RunProbe(t Target, w *Window) (*Probe, error) {
	p := &Probe{Target: t}
	chip, err := w.Read(AddrChipWindow, 8)
	if err != nil {
		return nil, fmt.Errorf("チップ窓: %w", err)
	}
	p.Chip = string(chip)
	state, err := w.ReadU16BE(t.StateAddr())
	if err != nil {
		return nil, fmt.Errorf("STATE: %w", err)
	}
	p.State = state
	for _, c := range t.Checks() {
		res := ProbeResult{Check: c}
		data, err := w.Read(c.Addr, c.Length)
		if err != nil {
			res.Err = err
			p.Results = append(p.Results, res)
			continue
		}
		res.Data = data
		if c.Expect != nil {
			res.Match = bytes.Equal(data, c.Expect)
		}
		p.Results = append(p.Results, res)
	}
	return p, nil
}

// Fresh は起動直後の boot0 状態 (チップ一致、STATE=0、全照合一致) か。
// 書き込みを伴う段階の前提条件。
func (p *Probe) Fresh() bool {
	if p.Chip != p.Target.Chip() || p.State != 0 {
		return false
	}
	for _, r := range p.Results {
		if r.Check.Expect != nil && (r.Err != nil || !r.Match) {
			return false
		}
	}
	return true
}
