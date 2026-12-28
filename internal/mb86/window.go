// SPDX-License-Identifier: MIT
// Copyright (c) 2026 musemugi1980

// Package mb86 は MB86 系 SoC の boot0 が提供するベンダリクエスト
// 0xBC のメモリ窓を扱う。プロトコルの根拠は GV-MVP/FZ (MB86H57A) の
// boot0 逆アセンブル解析 (boot0/ANALYSIS.md §2):
//
//   - アドレスは 24 ビット。wValue = (addr>>8)&0xFF00、wIndex = addr&0xFFFF
//   - wValue の下位バイトはフラグ。最下位ビット 1 はマスク付き書き込み
//   - 0x80000 ≤ addr < 0xA0000 は boot0 が (addr&0x3FFFF)+0xF00000 へ変換する
//   - それ以外のアドレスは CPU アドレスとしてそのまま使われる
//   - 転送は RAM バッファ 0xC4614 (データ域 64 バイト) を経由するため、
//     1 回の転送は 64 バイトまでに区切る
package mb86

import (
	"encoding/binary"
	"fmt"
)

// Transport は制御転送の送り先。usbfs.Device と usbdev.Mock が満たす。
type Transport interface {
	Control(requestType, request byte, value, index uint16, data []byte, timeoutMS uint32) (int, error)
}

const (
	reqWindow = 0xBC

	rtWindowIn  = 0xC0
	rtWindowOut = 0x40

	// MaxChunk は 1 回の窓転送の上限 (boot0 の staging バッファ長)。
	MaxChunk = 64

	timeoutMS = 2000
)

// CPUAddrForWindow は窓アドレスを CPU アドレスへ変換する。
// boot0 は 0x80000 ≤ addr < 0xA0000 の窓アドレスを
// (addr&0x3FFFF)+0xF00000 へ変換してから参照する。それ以外の
// アドレスは CPU アドレスとしてそのまま使われる。
// 機材内プログラム (body) が直接参照するアドレスは、窓ではなく
// こちらの変換後の CPU アドレスで渡すこと (例: STATE の窓
// 0x82008 は CPU 0xF02008)。
func CPUAddrForWindow(addr uint32) uint32 {
	if addr >= 0x80000 && addr < 0xA0000 {
		return (addr & 0x3FFFF) + 0xF00000
	}
	return addr
}

// Window は 1 台の機器への窓アクセス。
type Window struct {
	t Transport
}

// NewWindow は Transport を包む窓を作る。
func NewWindow(t Transport) *Window { return &Window{t: t} }

func splitAddr(addr uint32) (value, index uint16) {
	return uint16((addr >> 8) & 0xFF00), uint16(addr & 0xFFFF)
}

func checkAddr(addr uint32, length int) error {
	if addr > 0xFFFFFF {
		return fmt.Errorf("アドレス 0x%x は 24 ビットを超える", addr)
	}
	if length < 0 || uint64(addr)+uint64(length) > 0x1000000 {
		return fmt.Errorf("範囲 [0x%x, +%d) が 24 ビット空間を超える", addr, length)
	}
	return nil
}

// Read は addr から length バイトを 64 バイトずつ区切って読む。
func (w *Window) Read(addr uint32, length int) ([]byte, error) {
	if err := checkAddr(addr, length); err != nil {
		return nil, err
	}
	out := make([]byte, 0, length)
	for len(out) < length {
		n := length - len(out)
		if n > MaxChunk {
			n = MaxChunk
		}
		a := addr + uint32(len(out))
		value, index := splitAddr(a)
		buf := make([]byte, n)
		got, err := w.t.Control(rtWindowIn, reqWindow, value, index, buf, timeoutMS)
		if err != nil {
			return nil, fmt.Errorf("窓読み 0x%x (%d バイト): %w", a, n, err)
		}
		if got != n {
			return nil, fmt.Errorf("窓読み 0x%x: %d バイト要求して %d バイト", a, n, got)
		}
		out = append(out, buf...)
	}
	return out, nil
}

// Write は data を addr へ 64 バイトずつ区切って書く (通常書き込み)。
func (w *Window) Write(addr uint32, data []byte) error {
	return w.write(addr, data, MaxChunk, 0)
}

// WriteWords は data を 4 バイトずつ区切って書く。フックや本体の導入で、
// 途中状態を見せないために使う書き方 (gateway の導入手順に倣う)。
func (w *Window) WriteWords(addr uint32, data []byte) error {
	if len(data)%4 != 0 {
		return fmt.Errorf("ワード書きは 4 の倍数長が必要 (got %d)", len(data))
	}
	return w.write(addr, data, 4, 0)
}

func (w *Window) write(addr uint32, data []byte, chunk int, flag uint16) error {
	if err := checkAddr(addr, len(data)); err != nil {
		return err
	}
	for off := 0; off < len(data); off += chunk {
		n := len(data) - off
		if n > chunk {
			n = chunk
		}
		a := addr + uint32(off)
		value, index := splitAddr(a)
		value |= flag
		got, err := w.t.Control(rtWindowOut, reqWindow, value, index, data[off:off+n], timeoutMS)
		if err != nil {
			return fmt.Errorf("窓書き 0x%x (%d バイト): %w", a, n, err)
		}
		if got != n {
			return fmt.Errorf("窓書き 0x%x: %d バイト送って %d バイト", a, n, got)
		}
	}
	return nil
}

// WriteOnce は区切らずに 1 回の OUT 転送で書く。DT295 のフック
// (8 バイトを 1 回の要求で書く) のような原子性が要る書き込み用。
func (w *Window) WriteOnce(addr uint32, data []byte) error {
	if err := checkAddr(addr, len(data)); err != nil {
		return err
	}
	value, index := splitAddr(addr)
	got, err := w.t.Control(rtWindowOut, reqWindow, value, index, data, timeoutMS)
	if err != nil {
		return fmt.Errorf("窓書き (一括) 0x%x: %w", addr, err)
	}
	if got != len(data) {
		return fmt.Errorf("窓書き (一括) 0x%x: %d バイト送って %d バイト", addr, len(data), got)
	}
	return nil
}

// WriteMasked32 はマスク付き書き込み (wValue 下位ビット 1) で
// 32 ビット語の一部を書く。データは値 4 バイト + マスク 4 バイトで、
// boot0 が *addr = (*addr & ~mask) | (value & mask) を行う。
// レジスターの部分更新 (チップ側の設定、I2C、取り込みブロック) 用。
func (w *Window) WriteMasked32(addr, value, mask uint32) error {
	if err := checkAddr(addr, 4); err != nil {
		return err
	}
	var data [8]byte
	binary.BigEndian.PutUint32(data[0:], value)
	binary.BigEndian.PutUint32(data[4:], mask)
	value16, index := splitAddr(addr)
	got, err := w.t.Control(rtWindowOut, reqWindow, value16|1, index, data[:], timeoutMS)
	if err != nil {
		return fmt.Errorf("窓マスク書き 0x%x: %w", addr, err)
	}
	if got != len(data) {
		return fmt.Errorf("窓マスク書き 0x%x: %d バイト送って %d バイト", addr, len(data), got)
	}
	return nil
}

// Write16Hi は語の上位 16 ビットだけを書く (マスク付き書き込み)。
func (w *Window) Write16Hi(addr uint32, value uint16) error {
	return w.WriteMasked32(addr, uint32(value)<<16, 0xFFFF0000)
}

// ControlRaw はベンダリクエストを直接送る (FZ の I2C プロキシ
// 0xBD など、窓以外の要求用)。
func (w *Window) ControlRaw(requestType, request byte, value, index uint16, data []byte) (int, error) {
	return w.t.Control(requestType, request, value, index, data, timeoutMS)
}

// bulkReader は bulk IN を持つ転送先 (usbfs.Device)。
type bulkReader interface {
	BulkRead(endpoint uint8, length int, timeoutMS uint32) ([]byte, error)
}

// BulkIn は bulk IN エンドポイントから読む。転送先が対応して
// いなければエラーにする (フェイク機器は未対応)。
func (w *Window) BulkIn(endpoint uint8, length int, timeoutMS uint32) ([]byte, error) {
	br, ok := w.t.(bulkReader)
	if !ok {
		return nil, fmt.Errorf("この転送先は bulk 読みに未対応")
	}
	return br.BulkRead(endpoint, length, timeoutMS)
}

// bulkStreamer は非同期の bulk IN 受信を始められる転送先。
// 戻り値は届いたデータのチャネルと停止関数。
type bulkStreamer interface {
	StartBulkStream(endpoint uint8, count, size, queue int) (<-chan []byte, func(), error)
}

// StartBulkIn は endpoint の bulk IN 受信を非同期に始める。
// 機器が送り始める前に URB を投げておくためのもので、ポンプの
// ように「送らせてから読む」順序では機器側のバッファが満ちて
// 止まる経路で使う。転送先が対応していなければエラーにする。
func (w *Window) StartBulkIn(endpoint uint8, count, size, queue int) (<-chan []byte, func(), error) {
	bs, ok := w.t.(bulkStreamer)
	if !ok {
		return nil, nil, fmt.Errorf("この転送先は bulk ストリームに未対応")
	}
	return bs.StartBulkStream(endpoint, count, size, queue)
}

// ControlOut は wValue / wIndex を直接指定する OUT 転送。
// DT295 のマーカ付き要求 (wValue 下位に 0x7D) のような、
// アドレス符号化に収まらない転送用。
func (w *Window) ControlOut(value, index uint16, data []byte) (int, error) {
	return w.t.Control(rtWindowOut, reqWindow, value, index, data, timeoutMS)
}

// ReadU32BE は 4 バイトを big-endian で読む (レジスター語用)。
func (w *Window) ReadU32BE(addr uint32) (uint32, error) {
	data, err := w.Read(addr, 4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(data), nil
}

// WriteU32BE は 4 バイトを big-endian で書く (レジスター語用)。
func (w *Window) WriteU32BE(addr uint32, v uint32) error {
	var data [4]byte
	binary.BigEndian.PutUint32(data[:], v)
	return w.WriteWords(addr, data[:])
}

// ReadU16BE は 2 バイトを big-endian で読む (STATE など)。
func (w *Window) ReadU16BE(addr uint32) (uint16, error) {
	b, err := w.Read(addr, 2)
	if err != nil {
		return 0, err
	}
	return uint16(b[0])<<8 | uint16(b[1]), nil
}
