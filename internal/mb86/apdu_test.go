// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

package mb86

import (
	"bytes"
	"fmt"
	"testing"
	"time"
)

// 実機の B-CAS カードの ATR (2026-12-28 に DT195 で読み取ったもの)。
var bcasATR = []byte{0x3b, 0xf0, 0x12, 0x00, 0xff, 0x91, 0x81, 0xb1, 0x7c, 0x45, 0x1f, 0x03, 0x99}

func TestParseATRBCAS(t *testing.T) {
	p, err := ParseATR(bcasATR)
	if err != nil {
		t.Fatal(err)
	}
	if p.Baudrate != 19200 {
		t.Fatalf("速度 %d (want 19200)", p.Baudrate)
	}
	if p.IFSC != 0x7C {
		t.Fatalf("IFSC %d (want 124)", p.IFSC)
	}
	if p.UseCRC {
		t.Fatal("EDC は LRC のはず")
	}
	// TB3 = 0x45 → BWI 4 → 100<<4 = 1600ms
	if p.BlockTimeout != 1600*time.Millisecond {
		t.Fatalf("ブロック待ち %s (want 1.6s)", p.BlockTimeout)
	}
}

func TestParseATRBad(t *testing.T) {
	if _, err := ParseATR([]byte{0x3b, 0xf0}); err == nil {
		t.Fatal("短い ATR はエラーのはず")
	}
	bad := append([]byte(nil), bcasATR...)
	bad[len(bad)-1] ^= 0xFF // TCK を壊す
	if _, err := ParseATR(bad); err == nil {
		t.Fatal("TCK 不一致はエラーのはず")
	}
}

// fakeCard は frameIO の偽物。台本 (受信フレーム) を順に返し、
// 送信フレームを記録する。台本のフレームは EDC 抜きで書き、
// 送受信の組み立てはセッションと同じ関数で補う。
type fakeCard struct {
	script [][]byte // PCB と INF の組を返すキュー
	sent   [][]byte
}

func (f *fakeCard) WriteFrame(frame []byte) error {
	f.sent = append(f.sent, append([]byte(nil), frame...))
	return nil
}

func (f *fakeCard) ReadFrame(time.Duration) ([]byte, error) {
	if len(f.script) == 0 {
		return nil, fmt.Errorf("台本切れ")
	}
	next := f.script[0]
	f.script = f.script[1:]
	return next, nil
}

// lrcFrame は NAD/PCB/LEN/INF/LRC のフレームを組み立てる。
func lrcFrame(pcb byte, inf []byte) []byte {
	frame := []byte{0x00, pcb, byte(len(inf))}
	frame = append(frame, inf...)
	var lrc byte
	for _, b := range frame {
		lrc ^= b
	}
	return append(frame, lrc)
}

func testSession(f *fakeCard) *T1Session {
	return NewT1Session(f, ATRParams{Baudrate: 19200, IFSC: 32, BlockTimeout: time.Second})
}

// RESYNCH と IFS の往復。
func TestT1Init(t *testing.T) {
	f := &fakeCard{script: [][]byte{
		lrcFrame(0xE0, nil),         // S(RESYNCH) 応答
		lrcFrame(0xE1, []byte{251}), // S(IFS) 応答
	}}
	s := testSession(f)
	if err := s.InitT1(); err != nil {
		t.Fatal(err)
	}
	if len(f.sent) != 2 {
		t.Fatalf("送信 %d 回", len(f.sent))
	}
	if !bytes.Equal(f.sent[0], lrcFrame(0xC0, nil)) {
		t.Fatalf("1 つ目が RESYNCH でない: % x", f.sent[0])
	}
	if !bytes.Equal(f.sent[1], lrcFrame(0xC1, []byte{251})) {
		t.Fatalf("2 つ目が IFS でない: % x", f.sent[1])
	}
}

// 短い APDU の 1 往復 (I ブロック同士)。
func TestT1TransmitSimple(t *testing.T) {
	want := []byte{0x01, 0x02, 0x03, 0x90, 0x00}
	f := &fakeCard{script: [][]byte{lrcFrame(0x00, want)}}
	s := testSession(f)
	resp, err := s.Transmit([]byte{0x90, 0x32, 0x00, 0x00, 0x00})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resp, want) {
		t.Fatalf("応答 % x (want % x)", resp, want)
	}
	if !bytes.Equal(f.sent[0], lrcFrame(0x00, []byte{0x90, 0x32, 0x00, 0x00, 0x00})) {
		t.Fatalf("送信フレーム: % x", f.sent[0])
	}
}

// カードが WTX を要求したら応答して待ち直すこと。
func TestT1TransmitWTX(t *testing.T) {
	want := []byte{0xAA, 0x90, 0x00}
	f := &fakeCard{script: [][]byte{
		lrcFrame(0xC3, []byte{0x02}), // S(WTX) 要求、倍率 2
		lrcFrame(0x00, want),
	}}
	s := testSession(f)
	resp, err := s.Transmit([]byte{0x90, 0x30, 0x00, 0x00, 0x00})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resp, want) {
		t.Fatalf("応答 % x", resp)
	}
	if len(f.sent) != 2 || !bytes.Equal(f.sent[1], lrcFrame(0xE3, []byte{0x02})) {
		t.Fatalf("WTX 応答を返していない: % x", f.sent)
	}
}

// 受信の連結 (カードが 2 ブロックに分けて返す) を R で促して繋ぐこと。
func TestT1TransmitChainedResponse(t *testing.T) {
	f := &fakeCard{script: [][]byte{
		lrcFrame(0x20, []byte{0x01, 0x02}),       // I(seq0, 連結あり)
		lrcFrame(0x40, []byte{0x03, 0x90, 0x00}), // I(seq1, 終わり)
	}}
	s := testSession(f)
	resp, err := s.Transmit([]byte{0x90, 0x32, 0x00, 0x00, 0x00})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resp, []byte{0x01, 0x02, 0x03, 0x90, 0x00}) {
		t.Fatalf("応答 % x", resp)
	}
	// 2 つ目の送信は R ブロック (次の連番 1 を要求 = 0x90)
	if len(f.sent) != 2 || !bytes.Equal(f.sent[1], lrcFrame(0x90, nil)) {
		t.Fatalf("R ブロック: % x", f.sent)
	}
}

// 送信の連結 (IFSC より長い APDU を 2 ブロックに分ける) と
// R ブロックでの受理確認。
func TestT1TransmitChainedSend(t *testing.T) {
	apdu := bytes.Repeat([]byte{0x55}, 40) // IFSC 32 → 32 + 8
	f := &fakeCard{script: [][]byte{
		lrcFrame(0x90, nil), // R(次連番 1) = 1 ブロック目受理
		lrcFrame(0x00, []byte{0x90, 0x00}),
	}}
	s := testSession(f)
	resp, err := s.Transmit(apdu)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resp, []byte{0x90, 0x00}) {
		t.Fatalf("応答 % x", resp)
	}
	if len(f.sent) != 2 {
		t.Fatalf("送信 %d 回", len(f.sent))
	}
	if f.sent[0][1] != 0x20 { // I(seq0, 連結)
		t.Fatalf("1 ブロック目 PCB 0x%02x", f.sent[0][1])
	}
	if f.sent[1][1] != 0x40 { // I(seq1)
		t.Fatalf("2 ブロック目 PCB 0x%02x", f.sent[1][1])
	}
}

// EDC が合わないフレームは再送で回復すること。
func TestT1RetryOnBadEDC(t *testing.T) {
	bad := lrcFrame(0x00, []byte{0x90, 0x00})
	bad[len(bad)-1] ^= 0xFF
	f := &fakeCard{script: [][]byte{
		bad,
		lrcFrame(0x00, []byte{0x90, 0x00}),
	}}
	s := testSession(f)
	resp, err := s.Transmit([]byte{0x90, 0x32, 0x00, 0x00, 0x00})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(resp, []byte{0x90, 0x00}) {
		t.Fatalf("応答 % x", resp)
	}
	if len(f.sent) != 2 {
		t.Fatalf("再送は 2 回のはず (got %d)", len(f.sent))
	}
}
