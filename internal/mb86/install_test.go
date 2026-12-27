// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"testing"

	"recmb86/internal/usbdev"
)

func outCalls(m *usbdev.Mock) []usbdev.ControlCall {
	var calls []usbdev.ControlCall
	for _, c := range m.Calls {
		if c.RequestType == rtWindowOut {
			calls = append(calls, c)
		}
	}
	return calls
}

func callAddr(c usbdev.ControlCall) uint32 {
	return uint32(c.Value&0xFF00)<<8 | uint32(c.Index)
}

// FZ: body の導入と読み戻しがフェイク機器で通ること。
func TestInstallBodyFakeFZ(t *testing.T) {
	tg := fzTarget()
	w := NewWindow(FakeDevice(tg))
	if err := InstallBody(tg, w); err != nil {
		t.Fatal(err)
	}
	back, err := w.Read(tg.BodyAddr(), len(tg.Body()))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(back, tg.Body()) {
		t.Fatal("読み戻しが違う")
	}
}

// FZ: フック導入が末尾側から書くことと、復元で原状に戻ること。
func TestInstallHookOrderAndRestoreFZ(t *testing.T) {
	tg := fzTarget()
	m := FakeDevice(tg)
	w := NewWindow(m)

	orig, err := SaveOriginals(tg, w)
	if err != nil {
		t.Fatal(err)
	}
	m.Reset()
	if err := tg.InstallHook(w); err != nil {
		t.Fatal(err)
	}
	calls := outCalls(m)
	if len(calls) == 0 {
		t.Fatal("OUT 転送がない")
	}
	if a := callAddr(calls[0]); a != AddrHook+LenHook-4 {
		t.Fatalf("最初の書き込み先 = 0x%x (末尾 0x%x のはず)", a, AddrHook+LenHook-4)
	}
	for i := 1; i < len(calls); i++ {
		if callAddr(calls[i]) >= callAddr(calls[i-1]) {
			t.Fatalf("書き込みが降順でない")
		}
	}
	patch, _ := hookPatch(fzStub)
	got, err := w.Read(AddrHook, LenHook)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, patch) {
		t.Fatal("フック窓の内容がパッチと違う")
	}
	if err := Restore(tg, w, orig); err != nil {
		t.Fatal(err)
	}
	got, err = w.Read(AddrHook, LenHook)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := DumpBytes(AddrHook, LenHook)
	if !bytes.Equal(got, want) {
		t.Fatal("復元後のフック窓が原状と違う")
	}
}

// FZ: Exchange がパケットを降順に書き、64 バイトの応答を返すこと。
// フェイク機器は body を実行しないため応答は要求のエコーになる。
func TestExchangeFakeFZ(t *testing.T) {
	tg := fzTarget()
	m := FakeDevice(tg)
	w := NewWindow(m)
	pkt := BuildPacket(tg, 7, OpPing, 0, 0)
	resp, err := tg.Exchange(w, pkt)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp) != PacketSize {
		t.Fatalf("応答は %d バイトのはず (got %d)", PacketSize, len(resp))
	}
	calls := outCalls(m)
	if len(calls) != PacketSize/4 {
		t.Fatalf("OUT は %d 回のはず (got %d)", PacketSize/4, len(calls))
	}
	if a := callAddr(calls[0]); a != AddrCtrlBlock+PacketSize-4 {
		t.Fatalf("最初の書き込み先 = 0x%x", a)
	}
	if a := callAddr(calls[len(calls)-1]); a != AddrCtrlBlock {
		t.Fatalf("最後の書き込み先 = 0x%x", a)
	}
	if !bytes.Equal(resp, pkt) {
		t.Fatal("フェイク機器では応答は要求のエコーのはず")
	}
	if PacketWord(resp, 4) != 7 {
		t.Fatal("連番が応答に残っていない")
	}
}

// DT295: フック導入が 1 回の 8 バイト転送で、復元で原状に戻ること。
func TestInstallHookDT295(t *testing.T) {
	tg := NewDT295Target()
	m := FakeDevice(tg)
	w := NewWindow(m)

	orig, err := SaveOriginals(tg, w)
	if err != nil {
		t.Fatal(err)
	}
	if len(orig.Body) != DT295BodySave {
		t.Fatalf("保存長は %d のはず (got %d)", DT295BodySave, len(orig.Body))
	}
	m.Reset()
	if err := tg.InstallHook(w); err != nil {
		t.Fatal(err)
	}
	calls := outCalls(m)
	if len(calls) != 1 || len(calls[0].Data) != 8 {
		t.Fatalf("フック書きは 8 バイト 1 回のはず (got %d 回)", len(calls))
	}
	got, err := w.Read(AddrDT295Hook, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, dt295Stub) {
		t.Fatal("フックの内容がスタブと違う")
	}
	if err := Restore(tg, w, orig); err != nil {
		t.Fatal(err)
	}
	got, err = w.Read(AddrDT295Hook, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, dt295OrigHook) {
		t.Fatal("復元後のフックが原状と違う")
	}
}

// DT295: Exchange がマーカ付き OUT (wValue 0x0C7D) の後に
// staging を読むこと。
func TestExchangeFakeDT295(t *testing.T) {
	tg := NewDT295Target()
	m := FakeDevice(tg)
	w := NewWindow(m)
	pkt := BuildPacket(tg, 3, OpPing, 0, 0)
	if PacketWord(pkt, 0) != PacketMagicDT295 {
		t.Fatal("magic が DNT1 でない")
	}
	resp, err := tg.Exchange(w, pkt)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp) != PacketSize {
		t.Fatalf("応答は %d バイトのはず", PacketSize)
	}
	calls := outCalls(m)
	if len(calls) != 1 {
		t.Fatalf("OUT は 1 回のはず (got %d)", len(calls))
	}
	if calls[0].Value != DT295MarkerValue {
		t.Fatalf("OUT の wValue = 0x%04x (0x0C7D のはず)", calls[0].Value)
	}
	if !bytes.Equal(resp, pkt) {
		t.Fatal("フェイク機器では応答は要求のエコーのはず")
	}
}
