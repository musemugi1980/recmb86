// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"testing"
)

func fzTarget() *FZTarget { return NewFZTarget(FZDefaultBodyAddr) }

// 窓のアドレス符号化と 64 バイト分割を Mock の記録で確認する。
func TestWindowReadEncodingAndChunking(t *testing.T) {
	m := FakeDevice(fzTarget())
	w := NewWindow(m)

	got, err := w.Read(AddrBodyXZ, 100) // 100 バイト → 64+36
	if err != nil {
		t.Fatal(err)
	}
	want, _ := DumpBytes(AddrBodyXZ, 100)
	if !bytes.Equal(got, want) {
		t.Fatalf("読みがダンプと違う")
	}
	if len(m.Calls) != 2 {
		t.Fatalf("制御転送は 2 回のはず (got %d)", len(m.Calls))
	}
	c0 := m.Calls[0]
	if c0.RequestType != rtWindowIn || c0.Request != reqWindow {
		t.Fatalf("1 回目: rt=0x%02x req=0x%02x", c0.RequestType, c0.Request)
	}
	// 0xEA61C → wValue=(0xEA61C>>8)&0xFF00=0x0E00、wIndex=0xA61C
	if c0.Value != 0x0E00 || c0.Index != 0xA61C {
		t.Fatalf("1 回目: value=0x%04x index=0x%04x", c0.Value, c0.Index)
	}
	c1 := m.Calls[1]
	if c1.Index != 0xA65C { // 0xEA61C+64 = 0xEA65C
		t.Fatalf("2 回目: index=0x%04x", c1.Index)
	}
}

// ワード書きが 4 バイトずつ送ることと、モデルへ反映されることを確認する。
func TestWindowWriteWords(t *testing.T) {
	m := FakeDevice(fzTarget())
	w := NewWindow(m)

	data := []byte{0x9f, 0x8c, 0x00, 0x0e, 0x10, 0x00, 0x97, 0x0c}
	if err := w.WriteWords(0xC5000, data); err != nil {
		t.Fatal(err)
	}
	if len(m.Calls) != 2 {
		t.Fatalf("制御転送は 2 回のはず (got %d)", len(m.Calls))
	}
	back, err := w.Read(0xC5000, len(data))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back, data) {
		t.Fatalf("読み戻しが違う: %x", back)
	}
	if err := w.WriteWords(0xC5000, []byte{1, 2, 3}); err == nil {
		t.Fatal("4 の倍数でない長さはエラーのはず")
	}
}

// 窓アドレスから CPU アドレスへの変換 (boot0 の変換規則) を確認する。
func TestCPUAddrForWindow(t *testing.T) {
	cases := []struct{ in, want uint32 }{
		{0x80000, 0xF00000},  // 変換範囲の先頭 (チップ窓)
		{AddrState, 0xF02008}, // STATE
		{0x9FFFF, 0xF1FFFF},  // 変換範囲の末尾 (& 0x3FFFF = 0x1FFFF)
		{0xA0000, 0xA0000},   // 範囲外はそのまま
		{AddrCtrlBlock, AddrCtrlBlock},
		{AddrHook, AddrHook},
	}
	for _, c := range cases {
		if got := CPUAddrForWindow(c.in); got != c.want {
			t.Fatalf("CPUAddrForWindow(0x%x) = 0x%x, want 0x%x", c.in, got, c.want)
		}
	}
}

// probe がフェイク FZ 機器で fresh 判定になることを確認する。
func TestRunProbeFakeFZ(t *testing.T) {
	tg := fzTarget()
	p, err := RunProbe(tg, NewWindow(FakeDevice(tg)))
	if err != nil {
		t.Fatal(err)
	}
	if p.Chip != "MB8AC018" {
		t.Fatalf("chip=%q", p.Chip)
	}
	if !p.Fresh() {
		t.Fatalf("fresh にならない: state=0x%04x results=%+v", p.State, p.Results)
	}
}

// STATE が 0 でない機器は fresh にならないことを確認する。
func TestRunProbeNotFresh(t *testing.T) {
	tg := fzTarget()
	w := NewWindow(FakeDevice(tg))
	if err := w.Write(AddrState, []byte{0x00, 0x11}); err != nil {
		t.Fatal(err)
	}
	p, err := RunProbe(tg, w)
	if err != nil {
		t.Fatal(err)
	}
	if p.Fresh() {
		t.Fatal("STATE=0x0011 は fresh ではない")
	}
}

// probe がフェイク DT295 機器で fresh 判定になることを確認する。
func TestRunProbeFakeDT295(t *testing.T) {
	tg := NewDT295Target()
	p, err := RunProbe(tg, NewWindow(FakeDevice(tg)))
	if err != nil {
		t.Fatal(err)
	}
	if p.Chip != "MB8AC031" {
		t.Fatalf("chip=%q", p.Chip)
	}
	if !p.Fresh() {
		t.Fatalf("fresh にならない: state=0x%04x results=%+v", p.State, p.Results)
	}
}
