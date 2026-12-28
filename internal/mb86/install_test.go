// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"encoding/binary"
	"bytes"
	"testing"

	"github.com/musemugi1980/reccommon/usbdev"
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

// XZ: フック導入が前半→後半の順で、復元が後半→前半の順に
// なること。郵便受けの初期化 (3 語) がフックより先に書かれる。
func TestInstallHookOrderAndRestoreXZ(t *testing.T) {
	tg := NewXZTarget()
	m := FakeDevice(tg)
	w := NewWindow(m)

	orig, err := SaveOriginals(tg, w)
	if err != nil {
		t.Fatal(err)
	}
	if len(orig.Body) != XZBodySave {
		t.Fatalf("保存長は %d のはず (got %d)", XZBodySave, len(orig.Body))
	}
	m.Reset()
	if err := tg.InstallHook(w); err != nil {
		t.Fatal(err)
	}
	calls := outCalls(m)
	// 郵便受け 3 語 + フック 2 回
	if len(calls) != 5 {
		t.Fatalf("OUT は 5 回のはず (got %d)", len(calls))
	}
	for i, want := range []uint32{AddrXZMailbox, AddrXZMailbox + 0x10, AddrXZMailbox + 0x14, AddrXZHook, AddrXZHook + 4} {
		if a := callAddr(calls[i]); a != want {
			t.Fatalf("書き込み %d の宛先 = 0x%x (0x%x のはず)", i, a, want)
		}
	}
	got, err := w.Read(AddrXZHook, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, xzStub) {
		t.Fatal("フックの内容がスタブと違う")
	}
	m.Reset()
	if err := tg.RestoreHook(w, orig.Hook); err != nil {
		t.Fatal(err)
	}
	calls = outCalls(m)
	if len(calls) != 2 || callAddr(calls[0]) != AddrXZHook+4 || callAddr(calls[1]) != AddrXZHook {
		t.Fatal("復元は後半→前半の順のはず")
	}
	got, err = w.Read(AddrXZHook, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, xzOrigHook) {
		t.Fatal("復元後のフックが原状と違う")
	}
}

// XZ: フェイク機器で probe が起動直後と判定すること。
func TestProbeFreshXZ(t *testing.T) {
	tg := NewXZTarget()
	w := NewWindow(FakeDevice(tg))
	p, err := RunProbe(tg, w)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Fresh() {
		t.Fatalf("起動直後と判定されない: chip=%q state=%d results=%+v", p.Chip, p.State, p.Results)
	}
}

// XZ: 本体が郵便受け (配置 +0x180) の手前に収まること。
func TestXZBodyFitsMailbox(t *testing.T) {
	if len(xzBody) >= 0x180 {
		t.Fatalf("xz body は 0x180 バイト未満のはず (got %d)", len(xzBody))
	}
}

// torne: フック導入が郵便受け 3 語 → 前半 → 後半の順で、
// 復元が後半 → 前半の順であること。原状とスタブも照合する。
func TestInstallHookOrderAndRestoreTorne(t *testing.T) {
	tg := NewTorneTarget()
	m := FakeDevice(tg)
	w := NewWindow(m)

	orig, err := SaveOriginals(tg, w)
	if err != nil {
		t.Fatal(err)
	}
	if len(orig.Body) != TorneBodySave {
		t.Fatalf("保存長は %d のはず (got %d)", TorneBodySave, len(orig.Body))
	}
	m.Reset()
	if err := tg.InstallHook(w); err != nil {
		t.Fatal(err)
	}
	calls := outCalls(m)
	if len(calls) != 5 {
		t.Fatalf("OUT は 5 回のはず (got %d)", len(calls))
	}
	for i, want := range []uint32{AddrTorneMailbox, AddrTorneMailbox + 0x10, AddrTorneMailbox + 0x14, AddrTorneHook, AddrTorneHook + 4} {
		if a := callAddr(calls[i]); a != want {
			t.Fatalf("書き込み %d の宛先 = 0x%x (0x%x のはず)", i, a, want)
		}
	}
	got, err := w.Read(AddrTorneHook, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, torneStub) {
		t.Fatal("フックの内容がスタブと違う")
	}
	m.Reset()
	if err := tg.RestoreHook(w, orig.Hook); err != nil {
		t.Fatal(err)
	}
	calls = outCalls(m)
	if len(calls) != 2 || callAddr(calls[0]) != AddrTorneHook+4 || callAddr(calls[1]) != AddrTorneHook {
		t.Fatal("復元は後半→前半の順のはず")
	}
	got, err = w.Read(AddrTorneHook, 8)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, torneOrigHook) {
		t.Fatal("復元後のフックが原状と違う")
	}
}

// torne: フェイク機器で probe が起動直後と判定すること。
func TestProbeFreshTorne(t *testing.T) {
	tg := NewTorneTarget()
	w := NewWindow(FakeDevice(tg))
	p, err := RunProbe(tg, w)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Fresh() {
		t.Fatalf("起動直後と判定されない: chip=%q state=%d results=%+v", p.Chip, p.State, p.Results)
	}
}

// torne: 本体が郵便受け (配置 +0x180) の手前に収まること。
func TestTorneBodyFitsMailbox(t *testing.T) {
	if len(torneBody) >= 0x180 {
		t.Fatalf("torne body は 0x180 バイト未満のはず (got %d)", len(torneBody))
	}
}

// torne: Exchange が郵便受け方式へ翻訳され、フェイクの本体
// 代行で PING / PEEK が通ること (起動の合図は XZ と同じ値)。
func TestExchangeFakeTorne(t *testing.T) {
	tg := NewTorneTarget()
	w := NewWindow(FakeDevice(tg))
	if err := InstallBody(tg, w); err != nil {
		t.Fatal(err)
	}
	if err := tg.InstallHook(w); err != nil {
		t.Fatal(err)
	}
	resp, err := tg.Exchange(w, BuildPacket(tg, 1, OpPing, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if PacketWord(resp, 8) != StatusOK || PacketWord(resp, 12) != 1 || PacketWord(resp, 20) != 1 {
		t.Fatalf("PING 応答が違う: %+v", resp)
	}
	resp, err = tg.Exchange(w, BuildPacket(tg, 2, OpPeek, CPUAddrForWindow(AddrChipWindow), 0))
	if err != nil {
		t.Fatal(err)
	}
	if PacketWord(resp, 8) != StatusOK || PacketWord(resp, 24) != 0x4D423841 { // 'MB8A'
		t.Fatalf("PEEK 応答が違う: 状態 %d、語 0x%08x", PacketWord(resp, 8), PacketWord(resp, 24))
	}
}

// XZ: Exchange が郵便受け方式へ翻訳され、フェイクの本体代行で
// PING / PEEK / PUMP が通ること。
func TestExchangeFakeXZ(t *testing.T) {
	tg := NewXZTarget()
	w := NewWindow(FakeDevice(tg))
	if err := InstallBody(tg, w); err != nil {
		t.Fatal(err)
	}
	if err := tg.InstallHook(w); err != nil {
		t.Fatal(err)
	}
	resp, err := tg.Exchange(w, BuildPacket(tg, 1, OpPing, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if PacketWord(resp, 8) != StatusOK || PacketWord(resp, 12) != 1 || PacketWord(resp, 20) != 1 {
		t.Fatalf("PING 応答が違う: %+v", resp)
	}
	resp, err = tg.Exchange(w, BuildPacket(tg, 2, OpPeek, CPUAddrForWindow(AddrChipWindow), 0))
	if err != nil {
		t.Fatal(err)
	}
	if PacketWord(resp, 8) != StatusOK || PacketWord(resp, 24) != 0x4D423841 { // 'MB8A'
		t.Fatalf("PEEK 応答が違う: 状態 %d、語 0x%08x", PacketWord(resp, 8), PacketWord(resp, 24))
	}
	pkt := BuildPacket(tg, 3, OpPump, 16, 0x200000)
	binary.BigEndian.PutUint32(pkt[20:], XZRingBase)
	resp, err = tg.Exchange(w, pkt)
	if err != nil {
		t.Fatal(err)
	}
	if PacketWord(resp, 8) != StatusOK || PacketWord(resp, 12) != 16 || PacketWord(resp, 16) != XZRingBase+16*512 {
		t.Fatalf("PUMP 応答が違う: 状態 %d、送出 %d、次 0x%08x",
			PacketWord(resp, 8), PacketWord(resp, 12), PacketWord(resp, 16))
	}
}
